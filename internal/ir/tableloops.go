package ir

import "slices"

// Separate iterations of a table interpreter before joining branch facts.
// Only the outer loop is peeled. Calls, data-dependent branches and inner
// loops remain ordinary control flow, including early error returns.
// A nil selection tries every helper. Report the changed names so the
// backend can price the expansions and request a narrower selection.
func (p *Program) SpecializeTables(selected map[string]bool) (*Program, []string) {
	if len(p.Tables) == 0 {
		return p, nil
	}
	type loop struct{ start, end, n int }
	lengths := map[string]int{}
	for _, t := range p.Tables {
		if len(t.Data) <= 64 {
			lengths[t.Name] = len(t.Data)
		}
	}
	if len(lengths) == 0 {
		return p, nil
	}
	loops := map[int]loop{}
	for j, f := range p.Funcs {
		if selected != nil && !selected[f.Name] {
			continue
		}
		if f.Name == "main" || f.Recursion != nil || len(f.Code) > 2048 {
			continue
		}
		start, end := len(f.Code), -1
		for pc, i := range f.Code {
			if i.Op == OpJmp && i.Target < pc && i.Target <= start {
				start, end = i.Target, pc
			}
		}
		if end < 0 {
			continue
		}
		for _, i := range f.Code[start : end+1] {
			if i.Op != OpLookup || i.Volatile {
				continue
			}
			if n := lengths[i.Name]; n > 0 {
				loops[j] = loop{start, end, n}
				break
			}
		}
	}
	if len(loops) == 0 {
		return p, nil
	}
	e := newEvaluator(p)
	q := *p
	q.RemovedTests = slices.Clone(p.RemovedTests)
	q.Unreachable = slices.Clone(p.Unreachable)
	q.Funcs = slices.Clone(p.Funcs)
	args := map[string][]knownBits{}
	var changed []string
	for _, j := range p.callerOrder() {
		f := &q.Funcs[j]
		a := args[f.Name]
		if l, ok := loops[j]; ok && len(a) == len(f.Params) && (l.n+1)*(len(f.Code)+len(f.Temps)) <= 65536 && e.steps > 0 {
			g, tail := peelTable(*f, l.start, l.end, l.n)
			values, live := e.flow(&g, a, nil)
			// A reachable fallback means the cursor or trip count wasn't
			// proved. Keep the original loop rather than a partial copy.
			if live != nil && !live[tail] && e.simplifyBits(&g, values, live, &q) {
				*f = q.removeEmptyBranches(g)
				// Discard temporary slots from pruned iterations.
				denseTemps(f)
				changed = append(changed, f.Name)
			}
		}
		if e.steps <= 0 {
			break
		}
		values, live := e.flow(f, a, nil)
		joinCallArgs(args, f, values, live, true)
	}
	if len(changed) == 0 {
		return p, nil
	}
	q.Unused = slices.Clone(p.Unused)
	if q.reachable(nil) != nil {
		return p, nil
	}
	q.pruneTables()
	q.discardResults(e, q.callerOrder())
	if q.Verify() != nil {
		return p, nil
	}
	return &q, changed
}

// Branches entering from outside always target the first copy. Every
// continue edge advances to the next copy, with the final loop intact.
func peelTable(f Func, start, end, n int) (Func, int) {
	g := f
	stride := end - start + 1
	g.Code = make([]Inst, 0, len(f.Code)+stride*n)
	g.Temps = slices.Clone(f.Temps)
	for pc, i := range f.Code {
		if pc < start || pc > end {
			if (i.Op == OpJmp || i.Op == OpJz) && i.Target > end {
				i.Target += stride * n
			}
			g.Code = append(g.Code, i)
			continue
		}
		if pc != start {
			continue
		}
		for copyID := 0; copyID <= n; copyID++ {
			if copyID > 0 {
				g.Temps = append(g.Temps, f.Temps...)
			}
			for _, op := range f.Code[start : end+1] {
				if op.Op == OpJmp || op.Op == OpJz {
					switch {
					case op.Target > end:
						op.Target += stride * n
					case op.Target == start:
						op.Target += stride * min(copyID+1, n)
					case op.Target > start:
						op.Target += stride * copyID
					}
				}
				if copyID > 0 {
					delta := copyID * len(f.Temps)
					op.Args = slices.Clone(op.Args)
					op.operands(func(id *int) { *id += delta })
					if op.definesTemp() {
						op.Dst += delta
					}
				}
				g.Code = append(g.Code, op)
			}
		}
	}
	return g, start + n*stride
}

// The IR has one definition per temporary, preceding all its uses.
func denseTemps(f *Func) {
	ids := make([]int, len(f.Temps))
	var types []Type
	for j := range f.Code {
		i := &f.Code[j]
		i.Args = slices.Clone(i.Args)
		i.operands(func(id *int) { *id = ids[*id] })
		if i.definesTemp() {
			ids[i.Dst] = len(types)
			types = append(types, f.Temps[i.Dst])
			i.Dst = len(types) - 1
		}
	}
	f.Temps = types
}
