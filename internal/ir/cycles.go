package ir

import (
	"fmt"
	"slices"
	"strings"
)

// Tarjan's algorithm runs after dispatch resolution, so even a call
// through a table contributes ordinary edges to the component.
func (p *Program) cycles() [][]int {
	ids := map[string]int{}
	for j, f := range p.Funcs {
		ids[f.Name] = j
	}
	order := make([]int, len(ids))
	low := make([]int, len(ids))
	active := make([]bool, len(ids))
	var stack []int
	var groups [][]int
	next := 0
	var visit func(int)
	visit = func(j int) {
		next++
		order[j], low[j], active[j] = next, next, true
		stack = append(stack, j)
		self := false
		for _, i := range p.Funcs[j].Code {
			if i.Op != OpCall {
				continue
			}
			k := ids[i.Name]
			self = self || j == k
			if order[k] == 0 {
				visit(k)
				low[j] = min(low[j], low[k])
			} else if active[k] {
				low[j] = min(low[j], order[k])
			}
		}
		if low[j] != order[j] {
			return
		}
		var g []int
		for {
			k := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			active[k] = false
			g = append(g, k)
			if k == j {
				break
			}
		}
		if self || len(g) > 1 {
			slices.Sort(g)
			groups = append(groups, g)
		}
	}
	for j := range p.Funcs {
		if order[j] == 0 {
			visit(j)
		}
	}
	return groups
}

func (p *Program) prepareCycles(a *addressPlan) bool {
	for _, g := range p.cycles() {
		for _, j := range g {
			f := p.Funcs[j]
			if f.Recursion != nil && !a.cycles[f.Name] {
				if a.cycles == nil {
					a.cycles = map[string]bool{}
				}
				a.cycles[f.Name] = true
				a.changed = true
			}
			for _, i := range f.Code {
				if i.Op == OpCall {
					for k, b := range i.Bases {
						if b != "" {
							a.require(formal(i.Name, k))
						}
					}
				}
			}
		}
	}
	return a.changed
}

func (p *Program) lowerCycles(files map[string]string) error {
	groups := p.cycles()
	if len(groups) == 0 {
		return nil
	}
	// Pointer specialization has already split shared interrupt callees.
	root := map[string]string{}
	defs := map[string]int{}
	for j, f := range p.Funcs {
		defs[f.Name] = j
	}
	var mark func(string, string)
	mark = func(n, r string) {
		if root[n] != "" {
			return
		}
		root[n] = r
		for _, i := range p.Funcs[defs[n]].Code {
			if i.Op == OpCall {
				mark(i.Name, r)
			}
		}
	}
	mark("main", "main")
	for _, n := range p.ThreadRoots {
		mark(n, n)
	}
	for _, n := range p.Interrupts {
		mark(n, n)
	}
	pools := map[string]*Object{}
	for _, g := range groups {
		members := map[string]bool{}
		var names []string
		depth := 0
		for _, j := range g {
			f := p.Funcs[j]
			members[f.Name] = true
			names = append(names, f.Name)
			if f.maxDepth > 0 && (depth == 0 || f.maxDepth < depth) {
				depth = f.maxDepth
			}
		}
		entry := map[string]bool{}
		for _, f := range p.Funcs {
			if members[f.Name] {
				continue
			}
			for _, i := range f.Code {
				if i.Op == OpCall && members[i.Name] {
					entry[i.Name] = true
				}
			}
		}
		bodies := map[string]Func{}
		for _, j := range g {
			f := p.Funcs[j]
			// A block boundary after the call forces even partially evaluated
			// expressions into explicit locals before computing the save set.
			old := f.Code
			f.Code = nil
			mapping := make([]int, len(old))
			var jumps []int
			for pc, i := range old {
				mapping[pc] = len(f.Code)
				if i.Op == OpJz || i.Op == OpJmp {
					jumps = append(jumps, len(f.Code))
				}
				if i.Op == OpParam {
					i.Op = OpLoad
					i.Name = argumentSlot(f.Name, int(i.Value))
				}
				f.Code = append(f.Code, i)
				if i.Op == OpCall && members[i.Name] && !(pc+1 < len(old) && old[pc+1].Op == OpRet && old[pc+1].X == i.Dst) {
					f.Code = append(f.Code, Inst{Op: OpJmp, Target: len(f.Code) + 1, Line: i.Line})
				}
			}
			for _, pc := range jumps {
				f.Code[pc].Target = mapping[f.Code[pc].Target]
			}
			f.Locals = slices.Clone(f.Locals)
			for k, t := range f.Params {
				f.Locals = append(f.Locals, Global{Name: argumentSlot(f.Name, k), Type: t})
			}
			f.RepairLifetimes()
			bodies[f.Name] = f
		}
		for _, j := range g {
			f := p.Funcs[j]
			if !entry[f.Name] {
				continue
			}
			r := cycleBuilder{recursion: recursion{lowerer: &lowerer{program: p, fn: &f}, prefix: "@cycle." + f.Name + ".", depth: depth}, bodies: bodies, names: names}
			if err := r.build(root[f.Name], pools); err != nil {
				return fmt.Errorf("recursion in %s: %w", strings.Join(names, ", "), err)
			}
			if len(entry) > 1 {
				cloneFrame(&f)
			}
			p.Funcs[j] = f
		}
	}
	for j := range p.Objects {
		if o := pools[p.Objects[j].Name]; o != nil {
			p.Objects[j] = *o
		}
	}
	return p.filterReachable(files, false)
}

func argumentSlot(name string, k int) string { return fmt.Sprintf("@cycle.arg.%s.%d", name, k) }

type cycleBuilder struct {
	recursion
	bodies      map[string]Func
	names       []string
	stack       *Object
	sp, base    string
	resident    int
	hasResident map[string]bool
	offsets     map[string]int
	xram        bool
}

func (r *cycleBuilder) load(name string, t Type, line int) int {
	return r.value(t, Inst{Op: OpLoad, Name: name, Line: line})
}

func (r *cycleBuilder) store(name string, x, line int) {
	r.emit(Inst{Op: OpStore, Name: name, X: x, Line: line})
}

func (r *cycleBuilder) local(name string, t Type) {
	r.fn.Locals = append(r.fn.Locals, Global{Name: name, Type: t})
}

func (r *cycleBuilder) position(delta, line int) int {
	x := r.load(r.sp, Uint, line)
	if delta == 0 {
		return x
	}
	return r.value(Uint, Inst{Op: OpAdd, X: x, Y: r.literal(Uint, int(uint16(delta)), line), Line: line})
}

func (r *cycleBuilder) advance(n, line int) {
	if n != 0 {
		r.store(r.sp, r.position(n, line), line)
	}
}

func (r *cycleBuilder) check(n, line int) {
	if !r.xram || n == 0 {
		return
	}
	if n > r.stack.Size {
		r.trap(line, "Recursion stack exceeded")
		return
	}
	full := r.value(Int, Inst{Op: OpGt, X: r.position(0, line), Y: r.literal(Uint, r.stack.Size-n, line), Line: line})
	r.emit(Inst{Op: OpJz, X: full, Target: r.pc() + 2, Line: line})
	r.trap(line, "Recursion stack exceeded")
}

func (r *cycleBuilder) allow(t Type) {
	if !slices.Contains(r.stack.RecordTypes, t) {
		r.stack.RecordTypes = append(r.stack.RecordTypes, t)
	}
}

func (r *cycleBuilder) access(i Inst) {
	off, ok := r.offsets[i.Name]
	if !ok {
		r.emit(i)
		return
	}
	line := i.Line
	idx := r.position(off-r.resident, line)
	add := func(x int) int {
		return r.value(Uint, Inst{Op: OpAdd, X: idx, Y: r.convert(x, Uint, token{Line: line}), Line: line})
	}
	switch i.Op {
	case OpAddr:
		i.X = add(i.X)
		i.WideIndex = r.stack.Size > 256
		if !i.WideIndex {
			i.X = r.convert(i.X, Byte, token{Line: line})
		}
	case OpALoad:
		i.X = add(i.X)
	case OpAStore:
		i.Y = add(i.Y)
	case OpLoad:
		i.Op = OpALoad
		i.X = idx
	case OpStore:
		i.Op = OpAStore
		i.Y = idx
	default:
		r.emit(i)
		return
	}
	if i.Op == OpALoad {
		r.allow(r.fn.Temps[i.Dst])
	}
	if i.Op == OpAStore {
		r.allow(r.fn.Temps[i.X])
	}
	i.Name = r.stack.Name
	r.emit(i)
}

type continuation struct {
	live     []Global
	size, pc int
}

// A single machine function owns all labels in a cycle. Its incoming ABI
// stays unchanged. Internal calls transfer evaluated arguments and jump.
// Objects with identity stay in place while scalar values live across
// the call are packed immediately above them, followed by the resume ID.
func (r *cycleBuilder) build(root string, pools map[string]*Object) error {
	f := r.fn
	line := f.DefinitionLine
	f.Code = nil
	f.Temps = nil
	f.Locals = nil
	f.Objects = nil
	f.Recursion = nil
	results, volatile := r.layout()
	sites := r.continuations()
	counted := r.program.recursionStack == 0 || r.depth != 0
	if err := r.reserve(root, pools, sites, volatile); err != nil {
		return err
	}
	for k, t := range f.Params {
		r.store(argumentSlot(f.Name, k), r.value(t, Inst{Op: OpParam, Value: uint64(k), Line: line}), line)
	}
	targets := map[string]int{}
	branches := map[int]string{r.emit(Inst{Op: OpJmp, Line: line}): f.Name}
	var returns []int
	site := 0
	for _, name := range r.names {
		b := r.bodies[name]
		targets[name] = r.pc()
		delta := len(f.Temps)
		f.Temps = append(f.Temps, b.Temps...)
		mapping := make([]int, len(b.Code))
		var jumps []int
		for pc, i := range b.Code {
			mapping[pc] = r.pc()
			i.Args = slices.Clone(i.Args)
			i.Bases = slices.Clone(i.Bases)
			if i.definesTemp() {
				i.Dst += delta
			}
			i.operands(func(x *int) { *x += delta })
			if i.Origin == "" && f.File != b.File {
				i.Origin = b.File
			}
			l := i.Line
			switch {
			case i.Op == OpRet:
				if i.X >= 0 {
					r.store(results[b.Ret], i.X, l)
				}
				returns = append(returns, r.emit(Inst{Op: OpJmp, Line: l}))
			case i.Op == OpJmp || i.Op == OpJz:
				jumps = append(jumps, r.emit(i))
			case i.Op == OpCall && r.bodies[i.Name].Name != "":
				suspend := !r.tail(b, pc)
				if suspend {
					c := &sites[site]
					if counted {
						r.guard(l)
					}
					r.check(c.size+r.resident, l)
					off := 0
					for _, v := range c.live {
						r.allow(v.Type)
						r.emit(Inst{Op: OpAStore, Name: r.stack.Name, X: r.load(v.Name, v.Type, l), Y: r.position(off, l), Line: l})
						off += v.Type.Width()
					}
					if len(sites) > 1 {
						r.emit(Inst{Op: OpAStore, Name: r.stack.Name, X: r.literal(Byte, site, l), Y: r.position(off, l), Line: l})
					}
					r.advance(c.size+r.resident, l)
					if counted {
						r.step(OpAdd, l)
					}
				}
				for k, x := range i.Args {
					r.store(argumentSlot(i.Name, k), x, l)
				}
				branches[r.emit(Inst{Op: OpJmp, Line: l})] = i.Name
				if suspend {
					c := &sites[site]
					site++
					c.pc = r.pc()
					r.advance(-c.size-r.resident, l)
					off := 0
					for _, v := range c.live {
						r.store(v.Name, r.value(v.Type, Inst{Op: OpALoad, Name: r.stack.Name, X: r.position(off, l), Line: l}), l)
						off += v.Type.Width()
					}
					if i.Dst >= 0 {
						r.emit(Inst{Op: OpLoad, Dst: i.Dst, Name: results[f.Temps[i.Dst]], Line: l})
					}
				}
			default:
				r.access(i)
			}
		}
		for _, pc := range jumps {
			f.Code[pc].Target = mapping[f.Code[pc].Target]
		}
	}
	for pc, n := range branches {
		f.Code[pc].Target = targets[n]
	}
	r.patch(returns...)
	r.dispatch(sites, counted, line)
	x := -1
	if f.Ret != Void {
		x = r.load(results[f.Ret], f.Ret, line)
	}
	r.emit(Inst{Op: OpRet, X: x, Line: line})
	if err := f.trim(); err != nil {
		return err
	}
	f.RepairLifetimes()
	return nil
}

func (r *cycleBuilder) layout() (map[Type]string, bool) {
	f := r.fn
	r.offsets = map[string]int{}
	r.hasResident = map[string]bool{}
	results := map[Type]string{}
	volatile := false
	for _, name := range r.names {
		b := r.bodies[name]
		f.Hot = max(f.Hot, b.Hot)
		types := map[string]Type{}
		for _, v := range b.Locals {
			types[v.Name] = v.Type
		}
		n := 0
		for _, o := range b.Objects {
			r.offsets[o.Name] = n
			pos := n
			for _, m := range o.Members {
				r.offsets[m] = pos
				if !o.Union {
					pos += types[m].Width()
				}
			}
			n += o.Size
		}
		// A spill and reload would introduce additional observable
		// accesses to a volatile automatic. Keep it resident as well.
		for _, v := range b.Locals {
			if _, ok := r.offsets[v.Name]; v.Volatile && !ok {
				r.offsets[v.Name] = n
				n += v.Type.Width()
			}
		}
		r.hasResident[name] = n != 0
		r.resident = max(r.resident, n)
		for _, v := range b.Locals {
			if _, ok := r.offsets[v.Name]; ok {
				volatile = volatile || v.Volatile
				continue
			}
			f.Locals = append(f.Locals, v)
		}
		if b.Ret != Void && results[b.Ret] == "" {
			s := fmt.Sprintf("%sresult.%d", r.prefix, b.Ret)
			results[b.Ret] = s
			r.local(s, b.Ret)
		}
	}

	return results, volatile
}

func (r *cycleBuilder) tail(b Func, pc int) bool {
	// Only the caller's resident objects are at risk of being overwritten.
	// Ancestors keep their own areas below the current frame.
	return !r.hasResident[b.Name] && pc+1 < len(b.Code) && b.Code[pc+1].Op == OpRet && b.Code[pc+1].X == b.Code[pc].Dst
}

func (r *cycleBuilder) continuations() []continuation {
	var sites []continuation
	for _, name := range r.names {
		b := r.bodies[name]
		for pc, i := range b.Code {
			if i.Op != OpCall || r.bodies[i.Name].Name == "" || r.tail(b, pc) {
				continue
			}
			c := continuation{}
			for _, v := range b.Locals {
				if _, ok := r.offsets[v.Name]; !ok && liveAfterCall(b.Code, pc, v.Name) {
					c.live = append(c.live, v)
					c.size += v.Type.Width()
				}
			}
			sites = append(sites, c)
		}
	}

	return sites
}

// The top points just beyond the current activation's resident objects.
// Nested components sharing the pool restore their incoming top on exit.
func (r *cycleBuilder) reserve(root string, pools map[string]*Object, sites []continuation, volatile bool) error {
	f := r.fn
	line := f.DefinitionLine
	if len(sites) > 256 {
		return fmt.Errorf("too many recursive continuations")
	}
	r.xram = r.program.recursionStack > 0
	counted := !r.xram || r.depth != 0
	if len(sites) > 0 {
		limit := &RecursionLimit{Depth: r.depth, Automatic: r.depth == 0, Component: strings.Join(r.names, ", "), ResidentBytes: r.resident}
		f.Recursion = limit
		for j := range sites {
			c := &sites[j]
			if len(sites) > 1 || r.xram && c.size+r.resident == 0 {
				c.size++
			}
			n := c.size + r.resident
			limit.FrameBytes = max(limit.FrameBytes, n)
			if j == 0 || n < limit.MinFrameBytes {
				limit.MinFrameBytes = n
			}
		}
		pool := r.prefix + "frames"
		size := r.program.recursionStack
		if r.xram {
			pool = "@rec.stack." + root
			limit.Stack = pool
			if need := r.resident + limit.FrameBytes; size < need {
				return fmt.Errorf("-recursion-stack=%d needs at least %d bytes for the outer activation and largest recursive edge", size, need)
			}
			if r.depth == 0 {
				limit.Depth = 1 + (size-r.resident)/limit.FrameBytes
			}
		} else {
			if r.depth == 0 {
				r.depth = 2
				limit.Depth = 2
			}
			size = r.resident + (r.depth-1)*limit.FrameBytes
			if size > 256 {
				return fmt.Errorf("depth %d requires %d bytes (bounded maximum 256), reduce max_depth or use -recursion-stack", r.depth, size)
			}
			size = max(size, limit.FrameBytes)
		}
		limit.StackBytes = size
		r.sp = pool + ".top"
		r.base = r.prefix + "base"
		r.stack = &Object{Name: pool, Members: []string{pool}, Array: true, Size: size, RecordTypes: []Type{Byte}}
		if r.xram {
			p := r.program
			if prev := pools[pool]; prev != nil {
				r.stack = prev
			} else {
				pools[pool] = r.stack
				if p.RAMRegions == nil {
					p.RAMRegions = map[string]string{}
				}
				p.RAMRegions[pool] = "XDATA"
				p.Globals = append(p.Globals, Global{Name: pool, Type: Byte, Volatile: true}, Global{Name: r.sp, Type: Uint})
				p.Objects = append(p.Objects, *r.stack)
			}
			r.local(r.base, Uint)
			r.store(r.base, r.position(0, line), line)
			r.check(r.resident, line)
		} else {
			f.Locals = append(f.Locals, Global{Name: pool, Type: Byte, Volatile: volatile})
			r.local(r.sp, Uint)
			r.store(r.sp, r.literal(Uint, 0, line), line)
		}
		r.advance(r.resident, line)
		if counted {
			r.local(r.prefix+"depth", Byte)
			r.writeDepth(r.literal(Byte, 0, line), line)
		}
	}

	return nil
}

func (r *cycleBuilder) dispatch(sites []continuation, counted bool, line int) {
	f := r.fn
	if len(sites) > 0 {
		var more int
		if counted {
			more = r.readDepth(line)
		} else {
			more = r.value(Int, Inst{Op: OpNe, X: r.position(-r.resident, line), Y: r.load(r.base, Uint, line), Line: line})
		}
		done := r.emit(Inst{Op: OpJz, X: more, Line: line})
		if counted {
			r.step(OpSub, line)
		}
		for k, c := range sites {
			if k == len(sites)-1 {
				r.emit(Inst{Op: OpJmp, Target: c.pc, Line: line})
				break
			}
			id := r.value(Byte, Inst{Op: OpALoad, Name: r.stack.Name, X: r.position(-r.resident-1, line), Line: line})
			neq := r.value(Int, Inst{Op: OpNe, X: r.convert(id, Uint, token{Line: line}), Y: r.literal(Uint, k, line), Line: line})
			r.emit(Inst{Op: OpJz, X: neq, Target: c.pc, Line: line})
		}
		r.patch(done)
		if r.xram {
			r.store(r.sp, r.load(r.base, Uint, line), line)
		} else {
			if r.stack.Size > 0 {
				f.Objects = []Object{*r.stack}
			}
		}
	}
}
