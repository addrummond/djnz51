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

// Price statement choices outside the size search. Each trial uses the
// complete linker, including scheduling and any staged inlining search.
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
	best := pickSpeed(base, report, edits, budgets, build)
	best.regions = nil
	return best, nil
}
