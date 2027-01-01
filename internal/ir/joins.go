package ir

import (
	"fmt"
	"maps"
	"math/bits"
	"slices"
)

// PropagateBits joins integer facts along runtime branches and across
// callers. The linked call graph is acyclic, so visit every caller before
// using any argument facts in its callees.
func (p *Program) PropagateBits() (*Program, error) {
	return p.propagateBits(false)
}

// ThreadFacts uses the disjoint call graphs before frame sharing. Price
// this separately because different constants can prevent a later merge.
func (p *Program) ThreadFacts() (*Program, error) { return p.propagateBits(true) }

func (p *Program) propagateBits(threadFacts bool) (*Program, error) {
	e := newEvaluator(p)
	// Only the table specialization candidate keys the linked cache on
	// values loaded from CODE. Keep ordinary table payloads patchable.
	e.tables = nil
	// An unaliased scalar can retain a branch fact until a write or
	// call. Interrupt-shared objects are marked volatile by the linker.
	globals := map[string]bool{}
	escaped := p.escapedGlobals()
	for _, g := range p.Globals {
		if !g.Volatile && !escaped[g.Name] {
			globals[g.Name] = true
		}
	}
	for _, o := range p.Objects {
		for _, name := range o.Members {
			delete(globals, name)
		}
	}
	q := *p
	q.RemovedTests = slices.Clone(p.RemovedTests)
	q.Unreachable = slices.Clone(p.Unreachable)
	q.Funcs = slices.Clone(p.Funcs)
	q.Unused = slices.Clone(p.Unused)
	order := p.callerOrder()
	e.summarizeReturns(p, order)
	args := map[string][]knownBits{}
	changed := q.foldFullWidthOffsets()
	var clones map[string]bool
	if threadFacts {
		var folded bool
		var err error
		q.SlotFolds = slices.Clip(p.SlotFolds)
		clones, folded, err = q.specializeSlots()
		if err != nil {
			return nil, err
		}
		changed = changed || folded
	}
	for _, j := range order {
		f := &q.Funcs[j]
		// Thread-specific input constants can split otherwise identical
		// helper bodies and prevent sharing their saved frames.
		if len(p.ThreadRoots) > 0 && (!threadFacts || clones[f.Name]) {
			args[f.Name] = make([]knownBits, len(f.Params))
		}
		edges := map[int]int{}
		values, live := e.flowEdges(f, args[f.Name], globals, edges)
		if values != nil && len(edges) > 0 {
			f.Code = slices.Clone(f.Code)
			for pc, target := range edges {
				f.Code[pc].Target = target
			}
			// The remaining predecessors may now agree on a constant.
			values, live = e.flow(f, args[f.Name], globals)
			changed = true
		}
		if len(p.ThreadRoots) == 0 || threadFacts {
			joinCallArgs(args, f, values, live, false)
		}
		if values != nil && e.simplifyBits(f, values, live, &q) {
			changed = true
		}
	}
	if q.discardResults(e, order) {
		changed = true
	}
	if !changed {
		return p, nil
	}
	if err := q.reachable(nil); err != nil {
		return nil, err
	}
	q.pruneTables()
	if err := q.Verify(); err != nil {
		return nil, fmt.Errorf("known-bit IR: %w", err)
	}
	return &q, nil
}

// Analyze callees first with unconstrained inputs. Only facts common to
// every reachable return can be used at arbitrary call sites. Keep this
// traversal independent of the budget for propagating caller facts.
func (e *evaluator) summarizeReturns(p *Program, order []int) {
	steps := e.steps
	e.returns = map[string]knownBits{}
	for _, j := range slices.Backward(order) {
		f := &p.Funcs[j]
		if f.Ret == Void || f.Ret.real() || f.Recursion != nil {
			continue
		}
		values, live := e.flow(f, make([]knownBits, len(f.Params)), nil)
		if live == nil {
			continue
		}
		for pc, i := range f.Code {
			if i.Op != OpRet || !live[pc] || i.X < 0 {
				continue
			}
			result := values[i.X]
			if other, ok := e.returns[f.Name]; ok {
				result = other.meet(result)
			}
			e.returns[f.Name] = result
		}
	}
	e.steps = steps
}

// Temporaries are block-local. Only unaliased, nonvolatile scalars
// carry information across edges. Each revisit can only remove proofs,
// including when a back edge invalidates an initial loop value.
func (e *evaluator) flow(f *Func, args []knownBits, globals map[string]bool) ([]knownBits, []bool) {
	return e.flowEdges(f, args, globals, nil)
}

// Collect shortcuts separately from the fixed point. A back edge can
// invalidate an early proof, so replace the decision on every revisit.
func (e *evaluator) flowEdges(f *Func, args []knownBits, globals map[string]bool, edges map[int]int) ([]knownBits, []bool) {
	if f.Recursion != nil || len(args) != len(f.Params) {
		return nil, nil
	}
	private := map[string]bool{}
	for _, l := range f.Locals {
		if o, ok := e.objects[l.Name]; ok && o.base == l.Name && !e.exposed[o.base] {
			private[l.Name] = true
		}
	}
	n := len(f.Code)
	leaders := make([]bool, n)
	leaders[0] = true
	for _, i := range f.Code {
		if i.Op == OpJmp || i.Op == OpJz {
			leaders[i.Target] = true
		}
	}
	type state map[string]knownBits
	incoming := make([]state, n)
	bounds := make([]guardFacts, n)
	queued := make([]bool, n)
	var work []int
	push := func(pc int, s state, guards guardFacts) {
		changed := false
		if incoming[pc] == nil {
			incoming[pc] = maps.Clone(s)
			if len(guards) != 0 {
				bounds[pc] = maps.Clone(guards)
			}
			changed = true
		} else {
			for k, v := range bounds[pc] {
				if value, ok := guards[k]; !ok || value != v {
					delete(bounds[pc], k)
					changed = true
				}
			}
			for name, b := range incoming[pc] {
				if m := b.meet(s[name]); m != b {
					incoming[pc][name] = m
					changed = true
				}
			}
		}
		if changed && !queued[pc] {
			work = append(work, pc)
			queued[pc] = true
		}
	}
	var scratch []knownBits
	branch := func(pc int, s state, g guardFacts) {
		target := f.Code[pc].Target
		if edges != nil && f.Code[target].Op == OpLoad && private[f.Code[target].Name] {
			delete(edges, pc)
			if scratch == nil {
				scratch = make([]knownBits, len(f.Temps))
			}
			if dst := e.constantSuccessor(f, target, s, private, scratch); dst != target {
				edges[pc] = dst
			}
		}
		push(target, s, g)
	}
	push(0, state{}, nil)
	values := make([]knownBits, len(f.Temps))
	live := make([]bool, n)
	// Each successor owns a snapshot. Reuse the working maps between
	// blocks, including revisits while computing the fixed point.
	s := state{}
	var guards guardFacts
	for len(work) > 0 {
		start := work[0]
		work = work[1:]
		queued[start] = false
		clear(s)
		maps.Copy(s, incoming[start])
		clear(guards)
		if len(bounds[start]) > 0 {
			if guards == nil {
				guards = guardFacts{}
			}
			maps.Copy(guards, bounds[start])
		}
	block:
		for pc := start; pc < n; pc++ {
			if pc != start && leaders[pc] {
				push(pc, s, guards)
				break
			}
			e.steps--
			if e.steps < 0 {
				return nil, nil
			}
			live[pc] = true
			i := f.Code[pc]
			switch i.Op {
			case OpRet:
				break block
			case OpJmp:
				branch(pc, s, guards)
				break block
			case OpJz:
				key, positive, track := comparisonGuard(f, start, pc, private)
				if track {
					if guards == nil {
						guards = guardFacts{}
					}
					if less, ok := guards[key]; ok {
						var result uint64
						if less == positive {
							result = 1
						}
						values[i.X] = exactBits(f.Temps[i.X], result)
					} else if len(guards) >= 16 {
						// Bound the state copied along long chains of tests.
						track = false
					}
				}
				b := values[i.X]
				if b.one == 0 {
					if track {
						guards[key] = !positive
					}
					branch(pc, refineEdge(f, start, pc, false, s, values, private, globals), guards)
				}
				if b.zero != f.Temps[i.X].mask() {
					if track {
						guards[key] = positive
					}
					push(pc+1, refineEdge(f, start, pc, true, s, values, private, globals), guards)
				}
				break block
			case OpParam:
				values[i.Dst] = args[i.Value]
			case OpStore:
				guards.forget(i.Name)
				if private[i.Name] {
					s[i.Name] = values[i.X]
				} else {
					delete(s, i.Name)
				}
			case OpLoad:
				values[i.Dst] = s[i.Name]
			case OpAStore:
				guards.forget(i.Name)
			case OpAsm:
				clear(guards)
				clear(s)
			case OpCall:
				for name := range s {
					if globals[name] {
						delete(s, name)
					}
				}
				if i.Dst >= 0 {
					values[i.Dst] = e.returns[i.Name]
				}
			default:
				if i.definesTemp() {
					values[i.Dst] = e.integerBits(f, i, values)
				}
			}
		}
	}
	return values, live
}

func (e *evaluator) simplifyBits(f *Func, values []knownBits, live []bool, q *Program) bool {
	var code []Inst
	edit := func(pc int, i Inst) {
		if code == nil {
			code = slices.Clone(f.Code)
		}
		code[pc] = i
	}
	drop := make([]bool, len(f.Code))
	derived := make([]bool, len(values))
	changed := false
	for pc, i := range f.Code {
		if !live[pc] {
			drop[pc] = true
			continue
		}
		if i.Op == OpJz {
			b := values[i.X]
			if b.one != 0 {
				drop[pc] = true
				changed = true
			} else if b.zero == f.Temps[i.X].mask() {
				i.Op = OpJmp
				edit(pc, i)
				changed = true
			}
		}
		if !i.definesTemp() || i.Op == OpConst {
			continue
		}
		// Literal-only trees already have a separate folding candidate.
		switch i.Op {
		case OpParam, OpLoad, OpALoad, OpLookup, OpCall, OpAsmOut, OpIndLoad, OpAddr:
			derived[i.Dst] = true
		default:
			f.Code[pc].operands(func(id *int) { derived[i.Dst] = derived[i.Dst] || derived[*id] })
		}
		// A known result does not make the call free of side effects.
		if i.Op == OpCall || i.Op == OpParam || !derived[i.Dst] || !values[i.Dst].exact(f.Temps[i.Dst]) {
			continue
		}
		edit(pc, Inst{Op: OpConst, Dst: i.Dst, Value: values[i.Dst].one, Line: i.Line, Origin: i.Origin, Optimization: i.Optimization})
		changed = true
	}
	if !changed {
		return false
	}
	if code == nil {
		code = f.Code
	}
	if !e.eliminatePlan(f.Name, code, nil, drop, len(values), nil) {
		return false
	}
	g, ok := q.rebuild(f, code, nil, drop, f.Temps)
	if ok {
		if q.Listing {
			// A peeled loop can take different branches on each iteration.
			// Record an operation only if every copy was unreachable.
			reached := map[int]bool{}
			for pc, i := range f.Code {
				if live[pc] {
					reached[i.Line] = true
				}
			}
			for pc, i := range f.Code {
				if !reached[i.Line] && i.Line > 0 {
					q.Unreachable = append(q.Unreachable, i.Line)
					reached[i.Line] = true
				}
				if i.Op == OpJz && live[pc] && (drop[pc] || code[pc].Op == OpJmp) {
					q.removedTest(i, drop[pc])
				}
			}
		}
		*f = g
	}
	return ok
}

// On an equality or upper-bound edge, recover the original scalar through
// integer promotions and an adjacent copy (as used by switch dispatch).
// Stop at any possible write between the load and the comparison.
func refineEdge(f *Func, start, pc int, taken bool, s map[string]knownBits, values []knownBits, private, globals map[string]bool) map[string]knownBits {
	if pc <= start {
		return s
	}
	cmp := f.Code[pc-1]
	equal := taken && cmp.Op == OpEq || !taken && cmp.Op == OpNe
	below := taken && cmp.Op == OpLt || !taken && cmp.Op == OpGe
	if cmp.Dst != f.Code[pc].X || !equal && !below {
		return s
	}
	x, y := cmp.X, cmp.Y
	if equal && !values[y].exact(f.Temps[y]) {
		x, y = y, x
	}
	if !values[y].exact(f.Temps[y]) {
		return s
	}
	fact := exactBits(f.Temps[x], values[y].one)
	if below {
		if f.Temps[x].Signed() || values[y].one == 0 {
			return s
		}
		fact = knownBits{zero: ^uint64(0) << bits.Len64(values[y].one-1)}
	}
	for j := pc - 2; j >= start; j-- {
		i := f.Code[j]
		switch i.Op {
		case OpCall, OpAsm, OpStore, OpAStore, OpIndStore:
			return s
		}
		if !i.definesTemp() || i.Dst != x {
			continue
		}
		switch i.Op {
		case OpConv:
			if f.Temps[i.X].Width() > f.Temps[x].Width() {
				return s
			}
			x = i.X
		case OpLoad:
			if !private[i.Name] && !globals[i.Name] {
				return s
			}
			if j > start && private[i.Name] {
				prev := f.Code[j-1]
				if prev.Op == OpStore && j >= start+2 && f.Code[j-2].Op == OpLoad && f.Code[j-2].Dst == prev.X && prev.Name == i.Name && f.Temps[prev.X] == f.Temps[x] {
					x = prev.X
					j--
					continue
				}
			}
			r := maps.Clone(s)
			fact.zero &= f.Temps[x].mask()
			fact.one &= f.Temps[x].mask()
			r[i.Name] = fact
			return r
		default:
			return s
		}
	}
	return s
}

func (p *Program) callerOrder() []int {
	var order []int
	index := map[string]int{}
	for j, f := range p.Funcs {
		index[f.Name] = j
	}
	seen := make([]bool, len(p.Funcs))
	var visit func(int)
	visit = func(j int) {
		if seen[j] {
			return
		}
		seen[j] = true
		for _, i := range p.Funcs[j].Code {
			if i.Op == OpCall {
				visit(index[i.Name])
			}
		}
		order = append(order, j)
	}
	for j := range p.Funcs {
		visit(j)
	}
	slices.Reverse(order)
	return order
}

// With a specialized base the physical argument represents an offset.
// Only propagate it to passes that preserve the associated base.
func joinCallArgs(args map[string][]knownBits, f *Func, values []knownBits, live []bool, offsets bool) {
	for pc, i := range f.Code {
		if i.Op != OpCall || live != nil && !live[pc] {
			continue
		}
		a, seen := args[i.Name]
		if !seen {
			a = make([]knownBits, len(i.Args))
			args[i.Name] = a
		}
		for k, id := range i.Args {
			var b knownBits
			if values != nil && (offsets || i.baseAt(k) == "") {
				b = values[id]
			}
			if seen {
				b = b.meet(a[k])
			}
			a[k] = b
		}
	}
}

// A branch target starts a fresh block. Only bypass a pure integer
// predicate on private locals, with no effects on either successor.
func (e *evaluator) constantSuccessor(f *Func, start int, s map[string]knownBits, private map[string]bool, values []knownBits) int {
	for pc := start; pc < min(len(f.Code), start+8); pc++ {
		i := f.Code[pc]
		if i.Atomic != nil || i.Volatile || i.IntToPtr || i.DepthLimit {
			break
		}
		if i.Op == OpJz {
			v := values[i.X]
			if v.one != 0 {
				return pc + 1
			}
			if v.exact(f.Temps[i.X]) {
				return i.Target
			}
			break
		}
		if !i.definesTemp() || f.Temps[i.Dst].real() {
			break
		}
		switch i.Op {
		case OpLoad:
			if !private[i.Name] {
				return start
			}
			values[i.Dst] = s[i.Name]
		case OpConst, OpConv, OpEq, OpNe:
			values[i.Dst] = e.integerBits(f, i, values)
		default:
			return start
		}
	}
	return start
}
