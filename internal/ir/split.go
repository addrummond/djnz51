package ir

import (
	"fmt"
	"slices"
)

// SplitCalls groups direct calls by a literal scalar argument. Keep the
// original function for runtime values, or for the first constant group
// when every call is known. The backend prices each partition separately.
func (p *Program) SplitCalls(visit func(*Program)) {
	p.SplitTrials(func(build func() *Program) {
		if q := build(); q != nil {
			visit(q)
		}
	})
}

// SplitTrials enumerates the same partitions in source order. The
// caller can specialize and verify each trial on its pricing worker.
// An invalid specialization returns nil.
func (p *Program) SplitTrials(visit func(func() *Program)) {
	p, mapping := p.FoldConstants()
	type site struct{ caller, pc int }
	calls := map[string][]site{}
	literals := make([]map[int]uint64, len(p.Funcs))
	for k, f := range p.Funcs {
		literals[k] = map[int]uint64{}
		for pc, i := range f.Code {
			switch i.Op {
			case OpConst:
				literals[k][i.Dst] = i.Value
			case OpCall:
				calls[i.Name] = append(calls[i.Name], site{k, pc})
			}
		}
	}
	for _, f := range p.Funcs {
		if len(calls[f.Name]) < 2 || f.Recursion != nil || f.HasHotAttribute() || len(f.Objects) != 0 {
			continue
		}
		if slices.ContainsFunc(f.Code, func(i Inst) bool { return i.Assembly() != nil }) {
			continue
		}
		for slot := range f.Params {
			groups := map[uint64][]site{}
			var values []uint64
			dynamic := false
			for _, s := range calls[f.Name] {
				i := p.Funcs[s.caller].Code[s.pc]
				v, ok := literals[s.caller][i.Args[slot]]
				if !ok || i.baseAt(slot) != "" {
					dynamic = true
					continue
				}
				if groups[v] == nil {
					values = append(values, v)
				}
				groups[v] = append(groups[v], s)
			}
			if !dynamic && len(values) > 0 {
				values = values[1:]
			}
			// Avoid multiplying large bodies for a small saving at each
			// call. Wide arithmetic may pay for several extra loop bodies.
			if len(values) == 0 || !worthSplitting(f, len(values), len(calls[f.Name])) {
				continue
			}
			visit(func() *Program {
				q := *p
				q.Funcs = slices.Clone(p.Funcs)
				q.MainMapping = mapping
				copied := map[int]bool{}
				for n, v := range values {
					g := f
					g.Name = fmt.Sprintf("%s.const%d", f.Name, n+1)
					g.Internal = true
					g.Code = slices.Clone(g.Code)
					cloneFrame(&g)
					q.Funcs = append(q.Funcs, g)
					for _, s := range groups[v] {
						caller := &q.Funcs[s.caller]
						if !copied[s.caller] {
							caller.Code = slices.Clone(caller.Code)
							copied[s.caller] = true
						}
						caller.Code[s.pc].Name = g.Name
					}
				}
				candidate := q.BindArguments()
				if candidate.Verify() != nil {
					return nil
				}
				candidate, err := candidate.PropagateBits()
				if err != nil {
					return nil
				}
				candidate, pcs := candidate.FoldConstants()
				if pcs != nil {
					candidate.mapMain(pcs)
				}
				if candidate.Verify() != nil {
					return nil
				}
				return candidate
			})
		}
	}
}

// A rough IR budget limits trials, never the final size decision.
func worthSplitting(f Func, copies, calls int) bool {
	budget := 6 * calls
	for _, i := range f.Code {
		switch i.Op {
		case OpDiv, OpMod:
			budget += 16 * f.Temps[i.Dst].Width()
		case OpMul, OpShr, OpShl:
			budget += 8 * f.Temps[i.Dst].Width()
		}
	}
	return copies*len(f.Code) <= budget
}
