package mcs51

import "github.com/addrummond/djnz51/internal/ir"

func (memo *searchMemo) tableVariants(p *ir.Program, trial bool) []*ir.Program {
	full, names := p.SpecializeTables(nil)
	if full == p {
		return nil
	}
	before, after := memo.tableSizes(p, full, trial)
	// A failed placement under this strategy says nothing about other
	// layouts. Leave the full candidate available to the normal search.
	if before == nil || after == nil {
		return []*ir.Program{full}
	}
	return selectTableVariants(p, full, names, before, after)
}

// Price all eligible readers together once, before choosing a layout.
func (memo *searchMemo) readerCosts(p *ir.Program, selected map[string]bool, trial bool) map[string]ir.ReaderCost {
	// Reader layout runs during linking, before mandatory assertions and
	// metadata have been evaluated. Price only a legal emission baseline.
	// The final layout owns any diagnostics from mandatory evaluation.
	p, _, err := evaluationPair(p)
	if err != nil {
		return nil
	}
	full, names := p.SpecializeTables(selected)
	if full == p {
		return nil
	}
	before, after := memo.tableSizes(p, full, trial)
	costs := map[string]ir.ReaderCost{}
	for _, name := range names {
		a, ok := before[name]
		b, found := after[name]
		if ok && found {
			costs[name] = ir.ReaderCost{Loop: a, Expanded: b}
		}
	}
	return costs
}

// Price the two sets of function bodies using a fixed placement strategy.
// Use an isolated memo so search history and listing options cannot change
// which variants participate in the linked cache key.
func (memo *searchMemo) tableSizes(p, full *ir.Program, trial bool) (map[string]int, map[string]int) {
	probe := new(searchMemo)
	if memo != nil {
		probe.target = memo.target
	}
	sizes := func(q *ir.Program) map[string]int {
		out, err := probe.emitCandidate(q, trial, nil, nil, true, nil, 2*outlinePasses, true, 0)
		if err != nil {
			return nil
		}
		return out.Map.FunctionBytes
	}
	return sizes(p), sizes(full)
}

func selectTableVariants(p, full *ir.Program, names []string, before, after map[string]int) []*ir.Program {
	compact, relaxed := map[string]bool{}, map[string]bool{}
	for _, name := range names {
		a, b := before[name], after[name]
		if b <= a {
			compact[name] = true
		}
		// Small increases can pay for themselves through shared code
		// or eliminated tables. Allow up to 50% growth in the relaxed set.
		if b <= a+a/2 {
			relaxed[name] = true
		}
	}
	// Recompute caller facts for each selection. Peeling a caller can
	// expose a constant argument that its original loop cannot prove.
	var variants []*ir.Program
	add := func(selected map[string]bool) {
		if len(selected) == len(names) {
			variants = append(variants, full)
		} else if len(selected) > 0 {
			if q, _ := p.SpecializeTables(selected); q != p {
				variants = append(variants, q)
			}
		}
	}
	add(relaxed)
	if len(compact) != len(relaxed) {
		add(compact)
	}
	return variants
}
