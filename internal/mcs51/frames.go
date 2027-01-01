package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"maps"
	"slices"
)

type frame struct {
	helperRoom bool
	bank       map[int]bool
	keep       int
	literals   []byte
	immediate  map[int]int
	locals     map[string]int
	parts      map[string]localPart
	scratch    int
	slots      []int
	params     []int
	incoming   map[int]int // Frame address to incoming register after promotion.
}

// Byte arguments arrive in the active bank, R5 through R3 by position. A
// non-leaf saves them before issuing any call. The caller writes wider
// arguments directly to their assigned frame slots, low byte first.
const registerArgs = 3

func argReg(n int) int { return 5 - n }

func operands(i ir.Inst, use func(int)) {
	switch i.Op {
	case ir.OpCall, ir.OpAsm:
		for _, id := range i.Args {
			use(id)
		}
	case ir.OpIndStore, ir.OpMul, ir.OpDiv, ir.OpMod, ir.OpAStore, ir.OpAnd, ir.OpOr, ir.OpXor, ir.OpShl, ir.OpShr, ir.OpAdd, ir.OpSub, ir.OpEq, ir.OpNe, ir.OpGt, ir.OpGe, ir.OpLt, ir.OpLe:
		use(i.Y)
		fallthrough
	case ir.OpAddr, ir.OpIndLoad, ir.OpALoad, ir.OpLookup, ir.OpConv, ir.OpStore, ir.OpJz, ir.OpRet:
		if i.X >= 0 {
			use(i.X)
		}
	}
}

// Parameter copies at entry can use the destination local as the
// incoming slot. Only fold a single read of each incoming value, before
// any branch targets, into a private scalar that has no earlier writes.
func entryInputs(f ir.Func, last []int, leaf bool) (map[int]string, []int) {
	if len(f.Params) == 0 {
		return nil, nil
	}
	scalar := map[string]bool{}
	for _, l := range f.Locals {
		scalar[l.Name] = !l.Volatile
	}
	for _, obj := range f.Objects {
		for _, name := range obj.Members {
			delete(scalar, name)
		}
	}
	stop := len(f.Code)
	reads := make([]int, len(f.Params))
	for _, i := range f.Code {
		switch i.Op {
		case ir.OpJmp, ir.OpJz:
			stop = min(stop, i.Target)
		case ir.OpParam:
			reads[i.Value]++
		}
	}
	inputs := map[int]string{}
	ends := make([]int, len(f.Params))
	for pc := 0; pc+1 < stop; pc += 2 {
		src, dst := f.Code[pc], f.Code[pc+1]
		if src.Op != ir.OpParam || dst.Op != ir.OpStore || dst.X != src.Dst {
			break
		}
		j := int(src.Value)
		if (!leaf || j >= registerArgs || !f.Params[j].IsByte()) && reads[j] == 1 && last[src.Dst] == pc+1 {
			if scalar[dst.Name] {
				inputs[j] = dst.Name
			} else {
				// The incoming value dies after its sole entry copy. A spilled
				// destination has its own lifetime in the placement solver.
				ends[j] = pc + 1
			}
		}
		delete(scalar, dst.Name)
	}
	return inputs, ends
}

// Verified temporaries are confined to a basic block. Reuse a byte only
// after its final use, including uses by the instruction defining the result.
func computeFrame(f ir.Func, p plan, base int, leaf bool) (frame, int) {
	fr := frame{slots: make([]int, len(f.Temps)), immediate: smallDivisors(f, p)}
	last := make([]int, len(f.Temps))
	for pc, i := range f.Code {
		operands(i, func(id int) { last[id] = pc })
	}
	if leaf && slices.ContainsFunc(f.Code, func(i ir.Inst) bool { return i.Op == ir.OpAsm }) {
		leaf = false
	}
	inputs, ends := entryInputs(f, last, leaf)
	fixed := 0
	for j, typ := range f.Params {
		addr := argReg(j)
		if (j >= registerArgs || !leaf || !typ.IsByte()) && inputs[j] == "" && ends[j] == 0 {
			addr = base + fixed
			fixed += width(typ)
		}
		fr.params = append(fr.params, addr)
	}
	// Locals keep a stable address throughout each activation. Place
	// them after saved parameters and before the reusable temporaries.
	if len(f.Locals) > 0 {
		fr.locals = make(map[string]int, len(f.Locals))
		fr.parts = frameParts(f)
		for _, l := range f.Locals {
			part := fr.parts[l.Name]
			if part.first == l.Name {
				fr.locals[l.Name] = base + fixed
				fixed += part.size
			} else {
				fr.locals[l.Name] = fr.locals[part.first] + part.offset
			}
		}
	}
	for j, name := range inputs {
		fr.params[j] = fr.locals[name]
	}
	// Incoming slots with a known last use share the temporary pool.
	// Reserve all their bytes until the entry store has executed.
	var until []int
	for j, end := range ends {
		if end != 0 {
			fr.params[j] = base + fixed + len(until)
			for range width(f.Params[j]) {
				until = append(until, end)
			}
		}
	}
	fr.keep = base + fixed
	limits := registerLimits(f, p)
	demand := p.byteDemand(f, nil)
	sizes := make([]int, len(f.Temps))
	reverse := p.frames != nil && p.frames.owner != nil && p.frames.owner.reverseSlots
	var regs registerFile
	for _, addr := range fr.params {
		if addr < 8 {
			regs[addr] = len(f.Code)
		}
	}
	scratchSize := 0
	for pc, i := range f.Code {
		if i.Op == ir.OpAsm {
			scratchSize = max(scratchSize, i.Assembly().Scratch)
			continue
		}
		// Keep argument slots as well as values needed after the call.
		// Callee argument setup can write its frame before the LCALL.
		if i.Op == ir.OpCall {
			for k, end := range until {
				if end >= pc {
					fr.keep = max(fr.keep, base+fixed+k+1)
				}
			}
		}
		switch i.Op {
		case ir.OpIndStore, ir.OpAStore, ir.OpStore, ir.OpRet, ir.OpJmp, ir.OpJz:
			continue
		}
		id := i.Dst
		if id < 0 || p.folded[id] || fr.immediate[id] != 0 {
			continue
		}
		n := width(f.Temps[id])
		switch i.Op {
		case ir.OpLookup, ir.OpConv, ir.OpCall, ir.OpAnd, ir.OpOr, ir.OpXor, ir.OpAdd, ir.OpSub, ir.OpShl, ir.OpMul, ir.OpEq, ir.OpNe, ir.OpLt, ir.OpLe, ir.OpGt, ir.OpGe:
			n = demand.need[id]
		case ir.OpShr:
			if demand.octet[i.X] {
				n = demand.need[id]
			}
		case ir.OpDiv, ir.OpMod:
			if r := demand.reductions[id]; r.kind == "shift" {
				n = max(demand.need[id], n-int(r.k/8))
			} else if demand.bytePair(i) || r.kind != "" && r.kind != "signedShift" {
				n = demand.need[id]
			}
		}
		sizes[id] = n
		if i.Op == ir.OpConst {
			fr.slots[id] = literalBase + len(fr.literals)
			for k := range n {
				fr.literals = append(fr.literals, byte(i.Value>>(8*k)))
			}
			continue
		}
		// Wide inputs occupy immutable frame storage. Their reads may
		// reference those bytes directly, even across nested calls.
		if i.Op == ir.OpParam && (n > 1 || inputs[int(i.Value)] != "") {
			fr.slots[id] = fr.params[i.Value]
			continue
		}
		multiply := i.Op == ir.OpMul && n > 1 && !demand.octetProduct(i) && !demand.wordProduct(i)
		if multiply && !demand.deferWordArithmetic {
			_, count := fr.productShift(f, i)
			multiply = count == 0
		}
		divide := (i.Op == ir.OpDiv || i.Op == ir.OpMod) && fr.immediate[i.Y] == 0 && demand.reductions[id].kind == ""
		if (multiply || divide) && !demand.bytePair(i) {
			// The long loop can own the bank once its inputs are captured.
			// Register lifetimes end one past the final read. Incoming leaf
			// arguments stay reserved independently of temporary lifetimes.
			if n == 4 && (i.Op == ir.OpMul || f.Temps[id] == ir.Ulong) &&
				!slices.ContainsFunc(regs[2:], func(end int) bool { return end > pc+1 }) &&
				!slices.ContainsFunc(fr.params, func(addr int) bool { return addr < 8 }) {
				if fr.bank == nil {
					fr.bank = map[int]bool{}
				}
				fr.bank[id] = true
			}
			size := n
			if n > 2 && f.Temps[id].Signed() && i.Op != ir.OpMul {
				size += n
			}
			scratchSize = max(scratchSize, size)
		}
		// A final use at the next call can use its incoming register
		// throughout evaluation. Earlier arguments cannot overwrite it.
		if n == 1 && last[id] == limits[pc] && last[id] > pc && f.Code[last[id]].Op == ir.OpCall {
			args := f.Code[last[id]].Args
			if j := slices.Index(args[:min(registerArgs, len(args))], id); j >= 0 && regs[argReg(j)] <= pc {
				fr.slots[id] = argReg(j)
				regs[argReg(j)] = last[id] + 1
				continue
			}
		}
		if last[id] < limits[pc] && last[id] > pc {
			if reg := regs.assign(f, pc, &fr, last, sizes, reverse, &demand); reg >= 0 {
				fr.slots[id] = reg
				continue
			}
		}
		off := 0
		for off < len(until) {
			free := true
			for _, lastUse := range until[off:min(off+n, len(until))] {
				if lastUse >= pc {
					free = false
					break
				}
			}
			if free {
				break
			}
			off++
		}
		// Prefer the last equally sized hole without increasing the frame.
		if reverse && off+n <= len(until) {
			for j := len(until) - n; j > off; j-- {
				if !slices.ContainsFunc(until[j:j+n], func(end int) bool { return end >= pc }) {
					off = j
					break
				}
			}
		}
		for len(until) < off+n {
			until = append(until, -1)
		}
		for k := range n {
			until[off+k] = max(pc, last[id])
		}
		fr.slots[id] = base + fixed + off
	}
	fr.scratch = base + fixed + len(until)
	return fr, fixed + len(until) + scratchSize
}

// Reverse postorder puts every caller before its callees. Starting each
// frame above all its callers permits sibling reuse even in a diamond DAG.
// Stack depth and frame bytes can have different worst paths.
func allocate(p *ir.Program, plans map[string]plan, base int, reuse bool, banks bankPlan) (Map, map[string]frame) {
	return planFrames(p, nil).allocate(p, plans, base, reuse, banks, 0)
}

// Resolve calls once for both ordinary and overlapping layouts. A retry
// retains the edges and discards all base, depth and helper decisions.
type frameGraph struct {
	ids         map[string]int
	edges       []int
	vertices    []frameVertex
	mainReturns bool
}

type frameVertex struct {
	start, end                     int
	base, depth, parent            int
	seen, noHelperRoom, helperRoom bool
	layout                         *frameLayout
}

func planFrames(p *ir.Program, facts []*functionFacts) *frameGraph {
	vertices := make([]frameVertex, len(p.Funcs))
	var mainReturns bool
	ids := make(map[string]int, len(vertices))
	for id := range p.Funcs {
		ids[p.Funcs[id].Name] = id
	}
	edges := make([]int, 0, len(vertices))
	for id, f := range p.Funcs {
		v := &vertices[id]
		v.start = len(edges)
		if facts != nil {
			for _, name := range facts[id].calls {
				edges = append(edges, ids[name])
			}
			if f.Name == "main" {
				mainReturns = facts[id].returns
			}
		} else {
			for _, i := range f.Code {
				if f.Name == "main" && i.Op == ir.OpRet {
					mainReturns = true
				}
				if i.Op == ir.OpCall {
					edges = append(edges, ids[i.Name])
				}
			}
		}
		v.end = len(edges)
	}
	return &frameGraph{ids: ids, edges: edges, vertices: vertices, mainReturns: mainReturns}
}

// A nonzero limit requests a feasibility check. Publish the per-function
// maps only for the layout that survives the stack reservation.
func (g *frameGraph) allocate(p *ir.Program, plans map[string]plan, base int, reuse bool, banks bankPlan, limit int) (Map, map[string]frame) {
	ids, edges, vertices := g.ids, g.edges, g.vertices
	m := Map{RAM: base, MainReturns: g.mainReturns}
	order := make([]int, 0, len(vertices))
	graph := func(root string, start int) (int, []string) {
		high := start
		order = order[:0]
		var visit func(int)
		visit = func(id int) {
			v := &vertices[id]
			if v.seen {
				return
			}
			v.seen = true
			v.depth = 0
			for _, child := range edges[v.start:v.end] {
				visit(child)
			}
			order = append(order, id)
		}
		entry := ids[root]
		visit(entry)
		vertices[entry].base = start
		vertices[entry].depth = 1
		deepest := entry
		for j := len(order) - 1; j >= 0; j-- {
			id := order[j]
			v := &vertices[id]
			name := p.Funcs[id].Name
			v.layout = frameAt(p.Funcs[id], plans[name], v.base, v.start == v.end)
			end := v.base + v.layout.size
			if !p.Funcs[id].SharedFrame {
				high = max(high, end)
			}
			if reuse {
				end = v.layout.fr.keep
			}
			for _, child := range edges[v.start:v.end] {
				w := &vertices[child]
				w.base = max(w.base, end)
				if w.depth < v.depth+1 {
					w.depth, w.parent = v.depth+1, id
					if w.depth > vertices[deepest].depth {
						deepest = child
					}
				}
			}
		}
		// Under pressure, pack from the top in callee-first order.
		// Preserve the graph high-water mark and root address.
		if reuse {
			for _, id := range order {
				if id == entry || p.Funcs[id].SharedFrame {
					continue
				}
				v := &vertices[id]
				name := p.Funcs[id].Name
				fixed := v.layout.fr.keep - v.base
				b := high - v.layout.size
				for _, child := range edges[v.start:v.end] {
					if !p.Funcs[child].SharedFrame {
						b = min(b, vertices[child].base-fixed)
					}
				}
				if b > v.base {
					v.base = b
					v.layout = frameAt(p.Funcs[id], plans[name], b, v.start == v.end)
				}
			}
		}
		// A leaf helper adds exactly one return address. Use only slack
		// in this root's reserved depth, even on the longest incoming path.
		for _, id := range order {
			v := &vertices[id]
			v.seen = false
			v.helperRoom = v.depth < vertices[deepest].depth || p.FirmwareIRQs && root != "main" && len(p.ThreadRoots) == 0
			v.noHelperRoom = v.noHelperRoom || !v.helperRoom
		}
		path := make([]string, vertices[deepest].depth)
		for j := len(path) - 1; j >= 0; j-- {
			path[j] = p.Funcs[deepest].Name
			deepest = vertices[deepest].parent
		}
		return high, path
	}
	m.RAM, m.StackPath = graph("main", base)
	m.Stack = 2 * len(m.StackPath)
	if !m.MainReturns {
		m.Stack -= 2
	}
	if len(p.ThreadRoots) > 0 {
		s := &Scheduler{SwitchBytes: switchBytes, TickHandler: p.TickHandler, Quantum: p.Quantum, TickHz: p.TickHz}
		m.Scheduler = s
		s.add("main", m.StackPath, m.Stack, base, m.RAM)
		for _, root := range p.ThreadRoots {
			start := m.RAM
			if p.SwapThreadFrames {
				start = base
			}
			end, path := graph(root, start)
			m.RAM = max(m.RAM, end)
			depth := 2 * (len(path) - 1)
			s.add(root, path, depth, vertices[ids[root]].base, end)
			if depth > m.Stack {
				m.Stack, m.StackPath = depth, path
			}
		}
		// Pack the common subgraph above every permanently resident
		// frame. Compute heights bottom up, then anchor leaves at the
		// top. This layout is identical along all incoming paths.
		heights := map[int]int{}
		var height func(int) int
		height = func(id int) int {
			if h, ok := heights[id]; ok {
				return h
			}
			v := vertices[id]
			h := 0
			for _, child := range edges[v.start:v.end] {
				h = max(h, height(child))
			}
			size := v.layout.size
			keep := size
			if reuse {
				keep = v.layout.fr.keep - v.base
			}
			heights[id] = max(size, keep+h)
			return heights[id]
		}
		for id, f := range p.Funcs {
			if f.SharedFrame {
				s.SharedBytes = max(s.SharedBytes, height(id))
			}
		}
		m.RAM += s.SharedBytes
		for id, h := range heights {
			f := p.Funcs[id]
			start := m.RAM - h
			v := &vertices[id]
			v.base = start
			v.layout = frameAt(f, plans[f.Name], start, v.start == v.end)
			// A shared callee must fit the smallest slack of all its callers.
			v.helperRoom = !v.noHelperRoom
		}
		if p.SwapThreadFrames {
			s.SharedBytes = m.RAM - base
		}
		s.Exchange = len(s.Slots) == 2
		for j := range s.Slots {
			s.Slots[j].Bytes += s.SharedBytes
		}
		s.Remaining = m.RAM
		s.Busy = m.RAM + 1
		m.RAM += 2
		// A tick may arrive between the voluntary LCALL and clearing EA.
		// Interrupts run above the suspended image during both copy loops.
		m.Stack += switchBytes
	}
	// Only equal-priority handlers can overlay their frames. Each
	// level adds its own worst call path to the suspended contexts.
	vectors := slices.Sorted(maps.Keys(p.Interrupts))
	levels := make([]int, 0, len(vectors))
	for _, v := range vectors {
		levels = append(levels, p.IRQPriorities[v])
	}
	slices.Sort(levels)
	for _, level := range slices.Compact(levels) {
		irqBase := m.RAM
		var worst Interrupt
		for _, v := range vectors {
			if p.IRQPriorities[v] != level {
				continue
			}
			name := p.Interrupts[v]
			high, path := graph(name, irqBase)
			m.RAM = max(m.RAM, high)
			irq := Interrupt{Priority: level, Bank: banks[level], FirmwareManaged: p.FirmwareIRQs, Vector: v, Address: 3 + 8*v, Handler: name, FrameBase: irqBase, FrameEnd: high, StackPath: path,
				Stack: 2 + saveBudget(banks[level]) + 2*len(path)}
			m.Interrupts = append(m.Interrupts, irq)
			if irq.Stack > worst.Stack {
				worst = irq
			}
		}
		m.Stack += worst.Stack
		m.StackPath = append(m.StackPath, worst.StackPath...)
	}
	if limit != 0 && m.RAM+m.Stack > limit {
		for i, v := range vertices {
			vertices[i] = frameVertex{start: v.start, end: v.end}
		}
		return g.allocate(p, plans, base, true, banks, 0)
	}
	m.Data = map[string]int{}
	m.FrameBase = make(map[string]int, len(vertices))
	m.Frames = make(map[string]int, len(vertices))
	frames := make(map[string]frame, len(vertices))
	if reuse {
		m.CallFloor = make(map[string]int, len(vertices))
	}
	for i, v := range vertices {
		if v.layout == nil {
			continue
		}
		name := p.Funcs[i].Name
		m.FrameBase[name], m.Frames[name] = v.base, v.layout.size
		fr := v.layout.fr
		fr.helperRoom = v.helperRoom
		frames[name] = fr
		if reuse {
			m.CallFloor[name] = fr.keep
		}
	}
	// Vector gaps must be filled in address order.
	slices.SortFunc(m.Interrupts, func(a, b Interrupt) int { return a.Vector - b.Vector })
	return m, frames
}
