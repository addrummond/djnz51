package mcs51

import (
	"errors"
	"github.com/addrummond/djnz51/internal/ir"
)

func (memo *searchMemo) measureHot(p *ir.Program, trial bool) (Output, error) {
	baseline, q, err := evaluationPair(p)
	if err != nil {
		return Output{}, err
	}
	out, err := memo.measureEvaluated(baseline, q, trial)
	if err == nil {
		out.finishDiagnostics(p)
	}
	return out, err
}

// Compare complete images since the same helper may still be needed by
// runtime calls. A requirement excludes the unevaluated variant.
func (memo *searchMemo) measureProgram(p, q *ir.Program, trial bool) (Output, error) {
	if memo != nil && memo.stats != nil {
		defer memo.stats.search.measure()()
	}
	if len(p.ThreadRoots) > 0 {
		out, err := memo.measureThreadProgram(q, trial)
		for _, t := range memo.tableVariants(q, trial) {
			opt, fail := memo.measureThreadProgram(t, trial)
			if fail == nil && (err != nil || compareImages(opt, out) < 0) {
				out, err = opt, nil
			}
		}
		return out, err
	}
	var staged Output
	stagedSearch := stageSearch(p)
	if memo == nil && stagedSearch {
		memo = new(searchMemo)
	}
	if memo != nil {
		instructions := func(program *ir.Program) int {
			n := 0
			for _, f := range program.Funcs {
				n += len(f.Code)
			}
			return n
		}
		workers := searchParallelism(max(instructions(p), instructions(q)))
		memo.slots = make(chan struct{}, workers-1)
		if cap(memo.outlines) != workers {
			memo.outlines = make(chan *outlineScratch, workers)
		}
	}
	if stagedSearch && !memo.exactRAM {
		// Cheaper arithmetic sequences can disrupt sharing and
		// change the greedy inlining path. Compare both forms on the
		// same graph once inlining is complete.
		memo.deferWordArithmetic = true
		memo.survey = true
		out, err := memo.comparePrograms(p, q, trial)
		memo.survey = false
		if err == nil {
			staged = memo.finishSurvey(out, trial)
		}
		memo.deferWordArithmetic = false
		if staged.Image != nil && fitsFlash(staged) {
			return staged, nil
		}
	}
	out, err := memo.comparePrograms(p, q, trial)
	// Ordinary candidate failures are common. Only pay for exhaustive
	// packing when none of the candidate images could be placed.
	if errors.Is(err, errPlacement) && memo != nil && !memo.exactRAM && !memo.survey {
		retry := &searchMemo{stats: memo.stats, exactRAM: true, target: memo.target, listing: memo.listing, profile: memo.profile, parent: memo}
		out, fail := retry.measureEvaluated(p, q, trial)
		if staged.Image != nil && (fail != nil || compareImages(staged, out) < 0) {
			return staged, nil
		}
		if fail != nil && retry.incomplete.Load() {
			return Output{}, errors.New("RAM placement search budget exhausted without finding a layout; feasibility unknown")
		}
		return out, fail
	}

	if err == nil {
		out = memo.trySchedule(out, trial)
	}
	if staged.Image != nil && (err != nil || compareImages(staged, out) < 0) {
		return staged, nil
	}
	return out, err
}

func (memo *searchMemo) comparePrograms(p, q *ir.Program, trial bool) (Output, error) {
	build := func(f *ir.Program) (Output, error) {
		return sizeRecursion(f, func(v *ir.Program) (Output, error) { return memo.measureAtDepth(v, trial) })
	}
	bits, err := q.PropagateBits()
	if err != nil {
		return Output{}, err
	}
	var base Output
	if p != q && !q.Required {
		var fail error
		base, fail = build(p)
		if fail != nil {
			base = Output{}
		}
	}
	budget := base
	if base.finalist != nil && q.TracedLoops && (base.Map.Placement.IndirectEnd > 128 || base.Map.Placement.ExternalEnd > 0) {
		budget.Map.Placement.DirectEnd = memo.registerBudget(base, trial)
	}
	// Survey variants share the same placement budget. Full searches
	// also own mutable inlining summaries and run one variant at a time.
	variants := []*ir.Program{q}
	if shared := q.ShareDefinitions(); shared != q {
		if err := shared.Verify(); err != nil {
			return Output{}, err
		}
		variants = append(variants, shared)
	}
	variants = append(variants, memo.tableVariants(q, trial)...)
	if compact := bits.ByteArguments(); compact != bits {
		variants = append(variants, compact)
	}
	if fields, err := bits.FoldFields(); err != nil {
		return Output{}, err
	} else if fields != bits {
		variants = append(variants, fields)
	}
	if loops := bits.OptimizeLoopValues(); loops != bits {
		variants = append(variants, loops)
	}
	if bits != q {
		variants = append(variants, bits)
	}
	if dispatch, err := bits.OptimizeDispatch(); err != nil {
		return Output{}, err
	} else if dispatch != bits {
		variants = append(variants, dispatch)
	}
	if fused := bits.FuseDivMod(); fused != bits {
		variants = append(variants, fused)
		if joined := fused.InlineValues(); joined != fused {
			variants = append(variants, joined)
		}
	}
	if joined := bits.InlineValues(); joined != bits {
		variants = append(variants, joined)
	}
	// Prove independence within each definition before copying its body.
	// Price the extra live values both with and without helper inlining.
	if reuse := q.ReuseRestrictedLoads(); reuse != q {
		variants = append(variants, reuse)
		if joined := reuse.InlineValues(); joined != reuse {
			variants = append(variants, joined)
		}
	}
	limit := 1
	if memo != nil && memo.survey {
		limit = len(variants)
	}
	results := make([]Output, len(variants))
	failures := make([]error, len(variants))
	memo.parallel(len(variants), limit, func(i int) {
		results[i], failures[i] = buildCandidate(variants[i], budget, build)
	})
	best, err := results[0], failures[0]
	for i := 1; i < len(results); i++ {
		if failures[i] == nil && (err != nil || compareImages(results[i], best) < 0) {
			best, err = results[i], nil
		}
	}
	if (base.Image != nil || base.probe != nil) && (err != nil || compareImages(base, best) < 0) {
		best, err = base, nil
	}

	if err == nil && memo != nil && memo.survey && best.finalist != nil {
		for i, other := range results {
			if failures[i] == nil {
				best.considerAlternate(other)
			}
		}
		best.considerAlternate(base)
	}
	return best, err
}

func buildCandidate(q *ir.Program, base Output, build func(*ir.Program) (Output, error)) (Output, error) {
	if q.TracedLoops && (base.Map.Placement.IndirectEnd > 128 || base.Map.Placement.ExternalEnd > 0) {
		// Smaller frames can make a large array fit in DATA, displacing
		// many hot scalars. Keep the original global budget for this trial.
		candidate := *q
		candidate.DirectLimit = base.Map.Placement.DirectEnd
		q = &candidate
	}
	out, err := build(q)
	if err == nil {
		remapMain(out, q.MainMapping)
		out.contributors = q.Contributors
	}
	return out, err
}

// Grow all automatic frames together, capping each at its own page
// limit. Probe complete layouts so interrupt frames, overlays, helper
// stack space and the flash cost of moving arrays all count.
func sizeRecursion(p *ir.Program, build func(*ir.Program) (Output, error)) (Output, error) {
	hi := 0
	for i := range p.Funcs {
		hi = max(hi, p.Funcs[i].DepthCapacity())
	}
	if hi == 0 {
		return reportDepth(p, build)
	}
	var best Output
	lo, ceiling := 3, hi
	for lo <= hi {
		n := hi
		if hi != ceiling && lo+1 < hi {
			n = (lo + hi) / 2
		}
		out, err := reportDepth(p.WithDepth(n), build)
		if err != nil || out.CheckFlash() != nil {
			hi = n - 1
			continue
		}
		best = out
		lo = n + 1
	}
	if best.Image == nil {
		return reportDepth(p, build)
	}
	return best, nil
}

func reportDepth(p *ir.Program, build func(*ir.Program) (Output, error)) (Output, error) {
	out, err := build(p)
	if err == nil {
		for _, f := range p.Funcs {
			if f.Recursion != nil {
				if out.Map.Recursion == nil {
					out.Map.Recursion = map[string]ir.RecursionLimit{}
				}
				out.Map.Recursion[f.Name] = *f.Recursion
			}
		}
	}
	return out, err
}
