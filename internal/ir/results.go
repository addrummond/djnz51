package ir

import "slices"

// Visit callers first so a discarded result can pass through forwarding
// functions. A result is optional only if every direct call discards it.
// Keep the ABI for entry points, recursion and speed-profiled functions.
func (q *Program) discardResults(e *evaluator, order []int) bool {
	called, needed, discard := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, j := range order {
		f := &q.Funcs[j]
		if called[f.Name] && !needed[f.Name] && f.Ret != Void && f.Recursion == nil && !f.HasHotAttribute() {
			g := *f
			g.Ret = Void
			code := slices.Clone(f.Code)
			for pc, i := range code {
				if i.Op == OpRet {
					code[pc].X = -1
				}
			}
			drop := e.deadResultCode(f, code)
			if out, ok := q.rebuild(&g, code, nil, drop, f.Temps); ok {
				*f = out
				discard[f.Name] = true
			}
		}
		used := make([]bool, len(f.Temps))
		for pc := range f.Code {
			f.Code[pc].operands(func(id *int) { used[*id] = true })
		}
		for _, i := range f.Code {
			if i.Op == OpCall {
				called[i.Name] = true
				if i.Dst >= 0 && used[i.Dst] {
					needed[i.Name] = true
				}
			}
		}
	}
	if len(discard) == 0 {
		return false
	}
	for j := range q.Funcs {
		f := &q.Funcs[j]
		copied := false
		for pc, i := range f.Code {
			if i.Op == OpCall && discard[i.Name] {
				if !copied {
					f.Code = slices.Clone(f.Code)
					copied = true
				}
				f.Code[pc].Dst = -1
			}
		}
	}
	return true
}

// Trace observable operations back to their operands. A private scalar
// connects each live load to its reaching stores. This lets a loop-carried
// recurrence die as a unit when only the return statement observes it.
func (e *evaluator) deadResultCode(f *Func, code []Inst) []bool {
	private := map[string]bool{}
	for _, l := range f.Locals {
		if o, ok := e.objects[l.Name]; ok && o.base == l.Name && !e.exposed[l.Name] && !l.Volatile {
			private[l.Name] = true
		}
	}
	for _, i := range code {
		if i.Op == OpAsm {
			delete(private, i.Name)
		}
	}
	for _, o := range f.Objects {
		for _, name := range o.Members {
			delete(private, name)
		}
	}
	stores := map[string][]int{}
	def := f.TempDefinitions()
	drop := make([]bool, len(code))
	var work []int
	for pc, i := range code {
		if !i.Volatile && i.Atomic == nil {
			switch i.Op {
			case OpStore:
				if private[i.Name] {
					stores[i.Name] = append(stores[i.Name], pc)
					drop[pc] = true
				}
			case OpLoad:
				drop[pc] = private[i.Name]
			case OpConst, OpParam, OpConv, OpAddr, OpLookup, OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpEq, OpNe, OpLt, OpLe, OpGt, OpGe:
				drop[pc] = true
			}
		}
		if !drop[pc] {
			work = append(work, pc)
		}
	}
	mark := func(pc int) {
		if drop[pc] {
			drop[pc] = false
			work = append(work, pc)
		}
	}
	reaching := f.ScalarStores()
	for len(work) > 0 {
		load := work[0]
		i := &code[load]
		work = work[1:]
		i.operands(func(id *int) { mark(def[*id]) })
		if i.Op == OpLoad && private[i.Name] && !reaching.Reaching(load, mark) {
			for _, pc := range stores[i.Name] {
				mark(pc)
			}
			delete(stores, i.Name)
		}
	}
	return drop
}
