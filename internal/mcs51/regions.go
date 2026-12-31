package mcs51

import (
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/ir"
)

// The result of mandatory planning is the first legal baseline. Compare
// optional specialization and loop expansion against that complete image.
func evaluationPair(p *ir.Program) (*ir.Program, *ir.Program, error) {
	q, err := p.Evaluate()
	if err == nil && q.Required {
		base := *q
		base.Required = false
		p = &base
		q, err = p.Evaluate()
	}
	return p, q, err
}

func (memo *searchMemo) measureEvaluated(p, q *ir.Program, trial bool) (Output, error) {
	out, err := memo.measureRegions(p, q, trial)
	out.Map.Metadata = q.Metadata
	return out, err
}

// Price statement choices outside the size search. Confirm each shortlisted
// change with full scheduling, inlining and placement.
func (memo *searchMemo) measureRegions(p, q *ir.Program, trial bool) (Output, error) {
	weights := map[string]int{}
	budgets := map[string]int{}
	var names []string
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			if r := i.Region; r != nil {
				weights[r.Key] = r.Level
				if r.Budget >= 0 {
					budgets[r.Key] = r.Budget
				}
				if !slices.Contains(names, f.Name) {
					names = append(names, f.Name)
				}
			}
		}
	}
	if len(names) == 0 {
		return memo.measureProgram(p, q, trial)
	}
	if memo == nil {
		memo = new(searchMemo)
	}
	profile := memo.profile
	memo.profile = nil
	defer func() { memo.profile = profile }()
	edits := p.RegionSites()
	if counted := p.WithLoopCounts(); counted != p {
		p = counted
		var err error
		q, err = p.Evaluate()
		if err != nil {
			return Output{}, err
		}
	}
	screen := len(edits) > 1 && len(p.ThreadRoots) == 0 && stageSearch(p) && !memo.exactRAM
	if screen {
		previous := memo.regions
		memo.regions = new(regionSurvey)
		defer func() { memo.regions = previous }()
	}
	base, err := memo.measureProgram(p, q, trial)
	if err != nil {
		return Output{}, err
	}
	if profile != nil {
		if _, err := speedWeights(p, base, profile); err != nil {
			return Output{}, err
		}
		peaks := map[string]uint64{}
		for _, span := range base.regions {
			for _, hit := range profile.Profile {
				if int(hit.PC) >= span.start && int(hit.PC) < span.end {
					peaks[span.key] = max(peaks[span.key], hit.Hits)
				}
			}
		}
		for k := range weights {
			weights[k] *= int(min(peaks[k], 1<<16))
		}
	}
	report := &SpeedReport{Function: strings.Join(names, ", "), DefaultBytes: len(base.Image), Decision: "no profitable speed changes", Weights: weights}
	build := func(choices []ir.SpeedSite) (Output, bool) {
		candidate, _, pcs := speedProgram(p, choices)
		if candidate == nil {
			return Output{}, false
		}
		evaluated, err := candidate.Evaluate()
		if err != nil {
			return Output{}, false
		}
		out, err := memo.measureProgram(candidate, evaluated, trial)
		if err != nil || out.CheckFlash() != nil {
			return Output{}, false
		}
		remapMain(out, pcs)
		return out, true
	}
	var plan []speedOption
	if screen {
		plan = memo.screenRegions(p, q, base, edits, weights, budgets, trial)
	}
	best, _ := (speedSearch{edits, build}).selectSpeed(base, report, budgets, plan)
	best.regions = nil
	return best, nil
}

// Screen large searches with a single link per trial. Keep surviving
// functions out of the single-use inliner and reuse the stack placement.
// Repack globals so memory-priority edits can still compete. Price the
// reference with the same shortcuts and leave flash limits to the full links.
func (memo *searchMemo) screenRegions(p, q *ir.Program, base Output, edits []ir.SpeedSite, weights, budgets map[string]int, trial bool) []speedOption {
	var keep []string
	for _, f := range p.Funcs {
		if _, ok := base.Map.FunctionBytes[f.Name]; ok {
			keep = append(keep, f.Name)
		}
	}
	link := memo
	emit := func(v *ir.Program) (Output, error) {
		if link != memo {
			v = memo.screenProgram(v, base.Map, trial)
		}
		v, _ = v.ForwardCallResults()
		v, _ = v.FoldConstants()
		v, _ = inlineExcept(v.BindArguments(), keep...)
		v, borrowed := borrowInputs(v)
		return link.emitCandidate(v, trial, nil, nil, base.Map.StackBase != 0, borrowed, base.Map.HelperStack, true, 0)
	}
	ref, err := emit(q)
	if err != nil {
		return nil
	}
	failed := false
	build := func(choices []ir.SpeedSite) (Output, bool) {
		v, _, _ := speedProgram(p, choices)
		if v == nil {
			return Output{}, false
		}
		v, err := v.Evaluate()
		if err != nil {
			return Output{}, false
		}
		out, err := emit(v)
		if err != nil {
			failed = true
		}
		return out, err == nil
	}
	report := &SpeedReport{Weights: weights}
	search := speedSearch{edits, build}
	_, plan := search.selectSpeed(ref, report, nil, nil)
	if failed {
		// A fixed stack or inlining choice may prevent a legal placement.
		return nil
	}
	// A mispriced first choice can force a retry of the whole prefix.
	// Check it on a scheduled link with ranked register promotion and the
	// baseline DATA limit. Re-rank only if that link predicts an overrun.
	if len(plan) < 2 || memo.regions == nil || memo.regions.family == "" || memo.regions.family == "table" {
		return plan
	}
	first := plan[0]
	budget, limited := budgets[first.site.Region]
	if !limited {
		return plan
	}
	link = &searchMemo{
		parent: memo, target: memo.target, listing: memo.listing, stats: memo.stats, outlines: memo.outlines,
		schedule: true, rankRegisters: true, deferWordArithmetic: true,
	}
	ref, err = emit(q)
	if err != nil {
		return plan
	}
	choices := []ir.SpeedSite{first.site}
	if first.local {
		choices = append(choices, search.localCode(first.site))
	}
	out, ok := build(choices)
	if !ok || len(out.Image)-len(ref.Image) <= budget {
		return plan
	}
	_, revised := search.selectSpeed(ref, &SpeedReport{Weights: weights}, nil, nil)
	if failed || len(revised) == 0 {
		return plan
	}
	return revised
}

// Reapply the winning rewrites to the edited program. Use the baseline
// placement only for screening. Final links independently prove each slot.
func (memo *searchMemo) screenProgram(q *ir.Program, m Map, trial bool) *ir.Program {
	r := memo.regions
	bits, err := q.PropagateBits()
	if err != nil {
		return q
	}
	variants, err := memo.programVariants(q, bits, trial)
	if err != nil {
		return q
	}
	for _, v := range variants {
		if v.family != r.family {
			continue
		}
		candidate := *v.p
		candidate.DirectLimit = r.direct
		p := &candidate
		if r.loop != nil {
			p, _ = r.loop(p)
		}
		if len(m.PointerBytes) > 0 {
			if slots := compactSlots(p, m, nil); len(slots) > 0 {
				if narrow, _ := compactStorage(p, slots); narrow.Verify() == nil {
					p = narrow
				}
			}
		}
		return p
	}
	return q
}
