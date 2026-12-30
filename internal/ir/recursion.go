package ir

import (
	"fmt"
	"slices"
)

// Use the compact scalar loop for standalone direct calls. Larger
// components and addressable frames are lowered after dispatch resolution.
func (p *lowerer) lowerRecursion(d declaration, depth int) error {
	f := p.fn
	self := func(i Inst) bool { return i.Op == OpCall && i.Name == f.Name }
	if !slices.ContainsFunc(f.Code, self) {
		return nil
	}
	// The loop reuses the current frame. An address passed to a child
	// must never start referring to that child's copy of the same local.
	supported := f.Name != "main" && !d.variadic && d.callback == nil && d.tag == "" && d.stored == 0 && len(f.Objects) == 0
	for _, handler := range p.program.Interrupts {
		if handler == f.Name {
			supported = false
		}
	}
	locals := slices.Clone(f.Locals)
	for k, t := range d.params {
		param := d.formalType(k)
		if param.vaList || param.stored != 0 || param.callback != nil || param.record.tag != "" {
			supported = false
		}
		locals = append(locals, Global{Name: p.paramSlot(k).name, Type: t})
	}
	automatic := make(map[string]bool, len(locals))
	for _, v := range locals {
		automatic[v.Name] = true
		if v.Volatile {
			supported = false
		}
	}
	for _, i := range f.Code {
		if supported && self(i) {
			if len(i.Args) != len(d.params) {
				return fmt.Errorf("wrong argument count for recursive call to %s", f.Name)
			}
			for k, arg := range i.Args {
				if f.Temps[arg] != d.params[k] {
					supported = false
				}
			}
		}
		for base := range i.addressBases {
			if automatic[base] {
				supported = false
			}
		}
	}
	if !supported || p.program.recursionStack != 0 || p.addresses.cycles[f.Name] {
		return nil
	}
	// Reuse the parameter slots only after evaluating every argument.
	// copyParameters inserts the initial incoming copies before the loop.
	code := f.Code
	mapping := make([]int, len(code))
	f.Code = nil
	var jumps []int
	calls := 0
	r := recursion{lowerer: p, prefix: "@rec." + f.Name + ".", depth: depth}
	for pc, i := range code {
		mapping[pc] = p.pc()
		if i.Op == OpJmp || i.Op == OpJz {
			jumps = append(jumps, p.pc())
		}
		if !self(i) {
			p.emit(i)
			continue
		}
		next := code[pc+1]
		if next.Op == OpRet && next.X == i.Dst {
			p.recur(i, 0)
			continue
		}
		if depth == 0 {
			// Start with one suspended caller. Whole-program placement
			// resizes the arrays and guards together before emission.
			r.depth = 2
		}
		if depth == 1 {
			f.Recursion = &RecursionLimit{Depth: 1}
			// The outer invocation occupies the entire allowance.
			p.trap(i.Line, "Recursion depth exceeded")
			continue
		}
		calls++
		r.guard(i.Line)
		p.emit(i)
		// Split the continuation so RepairLifetimes materializes expression
		// values such as the first recursive result in fib(n-1)+fib(n-2).
		p.emit(Inst{Op: OpJmp, Target: p.pc() + 1, Line: i.Line})
	}
	for _, pc := range jumps {
		f.Code[pc].Target = mapping[f.Code[pc].Target]
	}
	if err := f.trim(); err != nil {
		return err
	}
	if calls == 0 {
		return nil
	}
	if calls > 256 {
		return fmt.Errorf("too many recursive call sites")
	}
	f.Recursion = &RecursionLimit{Depth: r.depth, Automatic: depth == 0}
	f.RepairLifetimes()
	return r.lower(calls)
}

func (p *lowerer) recur(call Inst, entry int) {
	for k, x := range call.Args {
		p.emit(Inst{Op: OpStore, Name: p.paramSlot(k).name, X: x, Line: call.Line})
	}
	p.emit(Inst{Op: OpJmp, Target: entry, Line: call.Line})
}

// The hardware call graph remains acyclic. Each suspended activation
// occupies one element of each save array. A byte selects the return
// site only when there are multiple non-tail calls.
type recursion struct {
	*lowerer
	prefix string
	depth  int
}

func (r recursion) literal(t Type, n, line int) int {
	return r.value(t, Inst{Op: OpConst, Value: uint64(n), Line: line})
}

func (r recursion) readDepth(line int) int {
	return r.value(Byte, Inst{Op: OpLoad, Name: r.prefix + "depth", Line: line})
}

func (r recursion) writeDepth(x, line int) {
	r.emit(Inst{Op: OpStore, Name: r.prefix + "depth", X: x, Line: line})
}

func (r recursion) step(op Operation, line int) {
	x := r.convert(r.readDepth(line), Int, token{Line: line})
	y := r.value(Int, Inst{Op: op, X: x, Y: r.literal(Int, 1, line), Line: line})
	r.writeDepth(r.convert(y, Byte, token{Line: line}), line)
}

func (r recursion) guard(line int) {
	x := r.convert(r.readDepth(line), Int, token{Line: line})
	limit := r.value(Int, Inst{Op: OpConst, Value: uint64(r.depth - 1), DepthLimit: true, Line: line})
	full := r.value(Int, Inst{Op: OpEq, X: x, Y: limit, Line: line})
	r.emit(Inst{Op: OpJz, X: full, Target: r.pc() + 2, Line: line})
	// Exceeding the declared bound traps before writing any save slot.
	r.trap(line, "Recursion depth exceeded")
}

func (r recursion) array(name string, t Type) error {
	size := (r.depth - 1) * t.Width()
	if size > 256 {
		return fmt.Errorf("max_depth requires %d bytes for a recursive save array (maximum 256)", size)
	}
	r.fn.Locals = append(r.fn.Locals, Global{Name: name, Type: t})
	r.fn.Objects = append(r.fn.Objects, Object{Name: name, Members: []string{name}, Size: size, Array: true})
	return nil
}

func (r recursion) offset(t Type, line int) int {
	at := token{Line: line}
	return r.byteOffset(r.convert(r.readDepth(line), Int, at), t, at)
}

// Find the values needed by the continuation. A store kills the incoming
// value on its path. Further calls preserve the suspended caller's state.
func liveAfterCall(code []Inst, pc int, name string) bool {
	seen := make([]bool, len(code))
	work := []int{pc + 1}
	for len(work) > 0 {
		pc = work[len(work)-1]
		work = work[:len(work)-1]
		if seen[pc] {
			continue
		}
		seen[pc] = true
		i := code[pc]
		if i.Name == name {
			if i.Op == OpLoad {
				return true
			}
			if i.Op == OpStore {
				continue
			}
		}
		if i.Op == OpJmp || i.Op == OpJz {
			work = append(work, i.Target)
		}
		if i.Op != OpJmp && i.Op != OpRet {
			work = append(work, pc+1)
		}
	}
	return false
}

func (r recursion) lower(count int) error {
	f := r.fn
	code := f.Code
	locals := slices.Clone(f.Locals)
	for k, t := range r.signature.params {
		locals = append(locals, Global{Name: r.paramSlot(k).name, Type: t})
	}
	f.Locals = append(f.Locals, Global{Name: r.prefix + "depth", Type: Byte})
	result, site := r.prefix+"result", r.prefix+"site"
	if f.Ret != Void {
		f.Locals = append(f.Locals, Global{Name: result, Type: f.Ret})
	}
	if count > 1 {
		if err := r.array(site, Byte); err != nil {
			return err
		}
	}
	line := f.DefinitionLine
	f.Code = nil
	r.writeDepth(r.literal(Byte, 0, line), line)
	entry := r.pc()
	mapping := make([]int, len(code))
	var jumps, returns, resume []int
	saved := map[string]bool{}
	for pc, i := range code {
		mapping[pc] = r.pc()
		switch {
		case i.Op == OpJmp || i.Op == OpJz:
			jumps = append(jumps, r.pc())
			r.emit(i)
		case i.Op == OpRet:
			if i.X >= 0 {
				r.emit(Inst{Op: OpStore, X: i.X, Name: result, Line: i.Line})
			}
			returns = append(returns, r.emit(Inst{Op: OpJmp, Line: i.Line}))
		case i.Op == OpCall && i.Name == f.Name:
			var live []Global
			for _, v := range locals {
				if !liveAfterCall(code, pc, v.Name) {
					continue
				}
				live = append(live, v)
				name := r.prefix + "save." + v.Name
				if !saved[name] {
					if err := r.array(name, v.Type); err != nil {
						return err
					}
					saved[name] = true
				}
				x := r.value(v.Type, Inst{Op: OpLoad, Name: v.Name, Line: i.Line})
				r.emit(Inst{Op: OpAStore, Name: name, X: x, Y: r.offset(v.Type, i.Line), Line: i.Line})
			}
			if count > 1 {
				r.emit(Inst{Op: OpAStore, Name: site, X: r.literal(Byte, len(resume), i.Line), Y: r.offset(Byte, i.Line), Line: i.Line})
			}
			r.step(OpAdd, i.Line)
			r.recur(i, entry)
			resume = append(resume, r.pc())
			for _, v := range live {
				x := r.value(v.Type, Inst{Op: OpALoad, Name: r.prefix + "save." + v.Name, X: r.offset(v.Type, i.Line), Line: i.Line})
				r.emit(Inst{Op: OpStore, Name: v.Name, X: x, Line: i.Line})
			}
			if i.Dst >= 0 {
				r.emit(Inst{Op: OpLoad, Name: result, Dst: i.Dst, Line: i.Line})
			}
		default:
			r.emit(i)
		}
	}
	for _, pc := range jumps {
		f.Code[pc].Target = mapping[f.Code[pc].Target]
	}
	r.patch(returns...)
	done := r.emit(Inst{Op: OpJz, X: r.readDepth(line), Line: line})
	r.step(OpSub, line)
	for k, target := range resume {
		if k == len(resume)-1 {
			r.emit(Inst{Op: OpJmp, Target: target, Line: line})
			break
		}
		id := r.value(Byte, Inst{Op: OpALoad, Name: site, X: r.offset(Byte, line), Line: line})
		match := r.value(Int, Inst{Op: OpNe, X: r.promote(id, token{Line: line}), Y: r.literal(Int, k, line), Line: line})
		r.emit(Inst{Op: OpJz, X: match, Target: target, Line: line})
	}
	r.patch(done)
	x := -1
	if f.Ret != Void {
		x = r.value(f.Ret, Inst{Op: OpLoad, Name: result, Line: line})
	}
	r.emit(Inst{Op: OpRet, X: x, Line: line})
	return f.trim()
}

// RecursionLimit counts the outer call and all suspended callers.
type RecursionLimit struct {
	Stack         string `json:",omitempty"`
	StackBytes    int    `json:",omitempty"`
	ResidentBytes int    `json:",omitempty"`
	FrameBytes    int    `json:",omitempty"`
	MinFrameBytes int    `json:",omitempty"`
	Component     string `json:",omitempty"`
	Depth         int
	Automatic     bool
}

// Only compiler-generated save arrays occur in a recursive frame.
// Each array can occupy at most one 256-byte page.
func (f *Func) DepthCapacity() int {
	if f.Recursion == nil || !f.Recursion.Automatic {
		return 0
	}
	n := 256
	if r := f.Recursion; r.FrameBytes > 0 {
		if r.Stack != "" {
			return 0
		}
		return min(n, 1+(256-r.ResidentBytes)/r.FrameBytes)
	}
	for _, o := range f.Objects {
		width := o.Size / (f.Recursion.Depth - 1)
		n = min(n, 1+256/width)
	}
	return n
}

// WithDepth preserves instruction indices for source maps and cache reuse.
func (p *Program) WithDepth(depth int) *Program {
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	for k, f := range p.Funcs {
		capacity := f.DepthCapacity()
		if capacity == 0 {
			continue
		}
		n := min(depth, capacity)
		f.Objects = slices.Clone(f.Objects)
		for j := range f.Objects {
			if r := f.Recursion; r.FrameBytes > 0 {
				f.Objects[j].Size = r.ResidentBytes + r.FrameBytes*(n-1)
				continue
			}
			f.Objects[j].Size = f.Objects[j].Size / (f.Recursion.Depth - 1) * (n - 1)
		}
		f.Code = slices.Clone(f.Code)
		for j, i := range f.Code {
			if i.DepthLimit {
				f.Code[j].Value = uint64(n - 1)
			}
		}
		limit := *f.Recursion
		limit.Depth = n
		if limit.FrameBytes > 0 {
			limit.StackBytes = limit.ResidentBytes + limit.FrameBytes*(n-1)
		}
		f.Recursion = &limit
		q.Funcs[k] = f
	}
	return &q
}
