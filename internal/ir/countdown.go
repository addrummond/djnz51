package ir

import "slices"

// A single-entry loop has a private scalar initialized before its header.
// [body,latch) is the payload. Evaluate only the control instructions,
// keeping the counter value at each body entry for optional unrolling.
type countedLoop struct {
	init, head, body, latch, end          int
	local                                 Global
	values                                []uint64
	final                                 uint64
	pure, exits, returns, cycle, observed bool
}

// Trace the inputs of a store or test backwards within its block. Include
// an embedded update (i-- or ++i) even if the test uses the old value.
func controlStart(code []Inst, last int, name string) int {
	need := map[int]bool{}
	for pc := last; pc >= 0; pc-- {
		i := &code[pc]
		switch i.Op {
		case OpJz:
			if pc != last {
				return -1
			}
		case OpStore:
			if i.Name != name {
				return -1
			}
		default:
			if !i.definesTemp() || !need[i.Dst] {
				return -1
			}
			delete(need, i.Dst)
		}
		i.operands(func(id *int) { need[*id] = true })
		if len(need) == 0 {
			return pc
		}
	}
	return -1
}

func analyzeLoop(f Func, end int) *countedLoop {
	return traceCountedLoop(f, end, 256)
}

func traceCountedLoop(f Func, end, limit int) *countedLoop {
	c := f.Code
	back := c[end].Target
	head := back
	// A jump to a trailing test gives the first iteration a distinct
	// entry edge. Follow it when computing the initial counter value.
	if head > 0 && c[head-1].Op == OpJmp && c[head-1].Target > head && c[head-1].Target < end {
		head--
	}
	if head < 2 || head >= end || c[head-1].Op != OpStore || end+1 >= len(c) {
		return nil
	}
	name := c[head-1].Name
	index := slices.IndexFunc(f.Locals, func(g Global) bool { return g.Name == name })
	if index < 0 || f.Locals[index].Volatile || f.Locals[index].Type.real() {
		return nil
	}
	for _, o := range f.Objects {
		if slices.Contains(o.Members, name) {
			return nil
		}
	}
	l := &countedLoop{init: controlStart(c, head-1, name), head: head, body: back, latch: end, end: end, local: f.Locals[index], pure: true}
	if l.init < 0 {
		return nil
	}

	// A conditional back edge can be a JZ or a JZ around an unconditional
	// jump. Otherwise look for the exit at the header, in either polarity.
	test := -1
	if c[end].Op == OpJz {
		test = end
	} else if c[end-1].Op == OpJz && c[end-1].Target == end+1 {
		test = end - 1
	}
	if test >= 0 {
		l.latch = controlStart(c, test, name)
		if l.latch <= back {
			return nil
		}
		if c[l.latch-1].Op == OpStore && c[l.latch-1].Name == name {
			l.latch = controlStart(c, l.latch-1, name)
		}
	} else {
		if head != back {
			return nil
		}
		for pc := head; pc < end; pc++ {
			if c[pc].Op == OpJmp || c[pc].Op == OpRet {
				return nil
			}
			if c[pc].Op != OpJz {
				continue
			}
			test = pc
			switch {
			case c[pc].Target == end+1:
				l.body = pc + 1
			case c[pc].Target == pc+2 && c[pc+1].Op == OpJmp && c[pc+1].Target == end+1:
				l.body = pc + 2
			default:
				return nil
			}
			break
		}
		if test < 0 {
			return nil
		}
		if c[end-1].Op == OpStore && c[end-1].Name == name {
			l.latch = controlStart(c, end-1, name)
		}
	}
	if l.latch <= l.body {
		return nil
	}

	// Only the initializer may enter from outside. Within the body, allow
	// branches to other body instructions, a continue to the update, or
	// an early exit. Never allow entry halfway through a control expression.
	for pc, i := range c {
		body := pc >= l.body && pc < l.latch
		if slices.Contains(i.Bases, name) {
			return nil
		}
		if i.Name == name {
			if i.Atomic != nil || i.Volatile || i.Op != OpLoad && i.Op != OpStore {
				return nil
			}
			if body && i.Op != OpLoad {
				return nil
			}
			if pc < l.init || pc > end {
				l.observed = true
			}
			if body || l.observed {
				l.pure = false
			}
		}
		if body {
			switch i.Op {
			case OpAsm, OpAsmOut:
				return nil
			case OpRet:
				l.returns = true
			case OpJmp, OpJz:
				if i.Target <= l.init || i.Target > end {
					l.exits = true
				} else if i.Target <= pc && !(i.Target == head && l.latch == end) {
					l.cycle = true
				}
			}
		}
		if i.Op != OpJmp && i.Op != OpJz || pc == end {
			continue
		}
		dst := i.Target
		if dst <= l.init || dst > end {
			continue
		}
		if pc == head && head != back && dst >= l.latch && dst < test {
			continue
		}
		if pc == test && dst == l.body {
			continue
		}
		if body && (dst >= l.body && dst <= l.latch || dst == head && l.latch == end) {
			continue
		}
		return nil
	}
	if !l.trace(f, limit) {
		return nil
	}
	return l
}

// Bound evaluation by the consumer's iteration limit. Use the same
// promotions, conversions and overflow checks as C constant expressions.
func (l *countedLoop) trace(f Func, limit int) bool {
	vals := make(map[int]int64)
	var counter int64
	initialized := false
	// Follow the actual edges, skipping the body. It cannot change the
	// counter and every path that repeats must reach the update.
	for pc := l.init; pc <= l.end; {
		if pc == l.body {
			if len(l.values) == limit || !initialized {
				return false
			}
			l.values = append(l.values, uint64(counter)&l.local.Type.mask())
			pc = l.latch
			continue
		}
		i := f.Code[pc]
		if i.Atomic != nil || i.Volatile || i.DepthLimit {
			return false
		}
		pc++
		switch i.Op {
		case OpJmp, OpJz:
			if i.Op == OpJmp || vals[i.X] == 0 {
				pc = i.Target
			}
		case OpLoad:
			if i.Name != l.local.Name || !initialized {
				return false
			}
			vals[i.Dst] = counter
		case OpStore:
			if i.Name != l.local.Name {
				return false
			}
			counter, initialized = vals[i.X], true
		case OpConst, OpConv, OpAdd, OpSub, OpLt, OpGt, OpLe, OpGe, OpEq, OpNe:
			if f.Temps[i.Dst].real() {
				return false
			}
			v, msg := constantValue(i, f.Temps, vals[i.X], vals[i.Y], true)
			if msg != "" {
				return false
			}
			vals[i.Dst] = v
		default:
			return false
		}
	}
	l.final = uint64(counter) & l.local.Type.mask()
	return len(l.values) > 0
}

// Countdowns builds a size candidate. An initial zero encodes 256 trips:
// the body always executes once before the unsigned byte is decremented.
func (p *Program) Countdowns() (*Program, []int) {
	return p.optimizeLoops(false)
}

// ReduceInduction combines countdowns with derived values and proven
// branches. Price this separately since extra live slots can cause spills.
func (p *Program) ReduceInduction() (*Program, []int) {
	return p.optimizeLoops(true)
}

func (p *Program) optimizeLoops(derived bool) (*Program, []int) {
	reduced := false
	var q *Program
	var pcs []int
	for j, f := range p.Funcs {
		if f.Recursion != nil {
			continue
		}
		var loops []*countedLoop
		for pc, i := range f.Code {
			if (i.Op != OpJmp && i.Op != OpJz) || i.Target >= pc {
				continue
			}
			// Limit the per-loop expression table to 64K values. A
			// nested loop may still use the simple countdown rewrite.
			l := analyzeLoop(f, pc)
			if l != nil && (l.pure || derived && !l.cycle && (l.latch-l.body)*len(l.values) <= 65536) {
				loops = append(loops, l)
			}
		}
		if len(loops) == 0 {
			continue
		}
		if q == nil {
			clone := *p
			clone.RemovedTests = slices.Clone(p.RemovedTests)
			clone.Funcs = slices.Clone(p.Funcs)
			q = &clone
		}
		mapping, changed := q.Funcs[j].countdowns(q, loops)
		if mapping == nil {
			return p, nil
		}
		reduced = reduced || changed
		if f.Name == "main" {
			pcs = mapping
		}
	}
	if q == nil || derived && !reduced {
		return p, nil
	}
	if reduced {
		q.Unused = slices.Clone(p.Unused)
		if q.reachable(nil) != nil || q.Verify() != nil {
			return p, nil
		}
		q.pruneTables()
	}
	return q, pcs
}

func (f *Func) countdowns(p *Program, loops []*countedLoop) ([]int, bool) {
	code := slices.Clone(f.Code)
	f.Temps = slices.Clone(f.Temps)
	f.Locals = slices.Clone(f.Locals)
	// Replace control ranges in one pass so inner loops and branches that
	// cross multiple edits all use the original instruction coordinates.
	edits := map[int][]Inst{}
	drop := make([]bool, len(code))
	reduced := false
	for _, l := range loops {
		name := l.local.Name
		if !l.pure {
			if !l.reduce(p, f, code, edits, drop) {
				continue
			}
			reduced = true
		}
		// A continue to a header test must advance derived values too.
		if l.latch == l.end {
			for pc := l.body; pc < l.latch; pc++ {
				i := &code[pc]
				if (i.Op == OpJmp || i.Op == OpJz) && i.Target == l.head {
					i.Target = l.latch
				}
			}
		}
		if !l.pure {
			continue
		}
		for j, g := range f.Locals {
			if g.Name == name {
				f.Locals[j].Type = Byte
			}
		}
		for pc := l.init; pc < l.body; pc++ {
			drop[pc] = true
		}
		for pc := l.latch; pc <= l.end; pc++ {
			drop[pc] = true
		}
		init, latch := f.byteCountdown(name, len(l.values), l.body, l.end+1, code[l.end].Trips)
		initStart, latchStart := len(edits[l.init]), len(edits[l.latch])
		edits[l.init] = append(edits[l.init], init...)
		edits[l.latch] = append(edits[l.latch], latch...)
		if p.Listing {
			info := l.description(f, "countdown")
			markOperations(edits[l.init][initStart:], info)
			update := *info
			update.Kind = "decrement"
			markOperations(edits[l.latch][latchStart:], &update)
		}
	}
	mapping := make([]int, len(code))
	f.Code = make([]Inst, 0, len(code))
	for pc, i := range code {
		mapping[pc] = len(f.Code)
		for _, v := range edits[pc] {
			v.Line, v.Origin, v.Region = i.Line, i.Origin, i.Region
			f.Code = append(f.Code, v)
		}
		if !drop[pc] {
			f.Code = append(f.Code, i)
		}
	}
	f.redirectBranches(mapping)
	if reduced {
		f.Objects = slices.Clone(f.Objects)
		if err := f.trimMapped(mapping); err != nil {
			return nil, false
		}
	}
	return mapping, reduced
}

// Use ordinary promoted subtraction and conversion. JZ skips the back
// edge when the new byte is zero. An initial zero encodes 256 trips.
func (f *Func) byteCountdown(name string, count, body, exit, trips int) ([]Inst, []Inst) {
	id := len(f.Temps)
	f.Temps = append(f.Temps, Byte, Byte, Int, Int, Int, Byte)
	return []Inst{
			{Op: OpConst, Dst: id, Value: uint64(count % 256)},
			{Op: OpStore, Name: name, X: id},
		}, []Inst{
			{Op: OpLoad, Name: name, Dst: id + 1},
			{Op: OpConst, Dst: id + 2, Value: 1},
			{Op: OpConv, Dst: id + 3, X: id + 1},
			{Op: OpSub, Dst: id + 4, X: id + 3, Y: id + 2},
			{Op: OpConv, Dst: id + 5, X: id + 4},
			{Op: OpStore, Name: name, X: id + 5},
			{Op: OpJz, X: id + 5, Target: exit},
			{Op: OpJmp, Target: body, Trips: trips},
		}
}
