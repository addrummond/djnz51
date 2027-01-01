package mcs51

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"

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
	// The flash bound belongs to the search. Discard it so fresh and
	// cached outputs have the same state after selection.
	out.imageEnd = 0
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
		memo.regions = &regionSurvey{programs: new(regionPrograms)}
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
	var programs *regionPrograms
	if memo.regions != nil {
		programs = memo.regions.programs
	}
	report := &SpeedReport{Function: strings.Join(names, ", "), DefaultBytes: len(base.Image), Decision: "no profitable speed changes", Weights: weights}
	build := func(choices []ir.SpeedSite) (Output, bool) {
		candidate, evaluated, pcs := programs.prepare(p, choices)
		if evaluated == nil {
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
	if screen && memo.regions != nil {
		plan = memo.screenRegions(p, q, base, edits, weights, budgets, trial)
	}
	best, _ := (speedSearch{edits: edits, build: build}).selectSpeed(base, report, budgets, plan)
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
	var failed atomic.Bool
	build := func(choices []ir.SpeedSite) (Output, bool) {
		_, v, _ := memo.regions.programs.prepare(p, choices)
		if v == nil {
			return Output{}, false
		}
		out, err := emit(v)
		if err != nil {
			failed.Store(true)
		}
		return out, err == nil
	}
	report := &SpeedReport{Weights: weights}
	search := speedSearch{edits: edits, build: build, workers: memo}
	_, plan := search.selectSpeed(ref, report, nil, nil)
	if failed.Load() {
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
	if failed.Load() || len(revised) == 0 {
		return plan
	}
	return revised
}

// Reapply the winning rewrites to the edited program. Use the baseline
// placement only for screening. Final links independently prove each slot.
func (memo *searchMemo) screenProgram(q *ir.Program, m Map, trial bool) *ir.Program {
	r := memo.regions
	variants, err := memo.rewrites(q, trial)
	if err != nil {
		return q
	}
	for _, v := range variants {
		if v.family != r.family {
			continue
		}
		candidate := *v.p
		candidate.DirectLimit = r.direct
		p, _ := r.loop.apply(&candidate)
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

// A region search has one input and one trial mode. Share immutable IR
// across the cheap link, scheduled ranking and full size search. Retain
// neither placement decisions nor scores across these different searches.
type regionPrograms struct {
	mu       sync.Mutex
	edits    []regionEdit
	variants map[*ir.Program][]programVariant
	retained int
}

const regionInstructionBudget = 128 << 10

type regionEdit struct {
	choices           []ir.SpeedSite
	source, evaluated *ir.Program
	pcs               []int
}

func (r *regionPrograms) prepare(p *ir.Program, choices []ir.SpeedSite) (*ir.Program, *ir.Program, []int) {
	if r != nil {
		r.mu.Lock()
		for _, e := range r.edits {
			if slices.Equal(e.choices, choices) {
				r.mu.Unlock()
				return e.source, e.evaluated, e.pcs
			}
		}
		r.mu.Unlock()
	}
	v, _, pcs := speedProgram(p, choices)
	if v == nil {
		return nil, nil, nil
	}
	q, err := v.Evaluate()
	if err != nil {
		return nil, nil, nil
	}
	if r != nil {
		r.mu.Lock()
		if n := irInstructionCount(v) + irInstructionCount(q); len(r.edits) < 32 && r.retained+n <= regionInstructionBudget {
			r.retained += n
			r.edits = append(r.edits, regionEdit{slices.Clone(choices), v, q, pcs})
		}
		r.mu.Unlock()
	}
	return v, q, pcs
}

func (memo *searchMemo) rewrites(q *ir.Program, trial bool) ([]programVariant, error) {
	var r *regionPrograms
	if memo != nil && memo.regions != nil {
		r = memo.regions.programs
	}
	if r != nil {
		r.mu.Lock()
		hit := r.variants[q]
		r.mu.Unlock()
		if hit != nil {
			return hit, nil
		}
	}
	bits, err := q.PropagateBits()
	if err != nil {
		return nil, err
	}
	vs, err := memo.programVariants(q, bits, trial)
	if err == nil && r != nil {
		n := 0
		for _, v := range vs {
			n += irInstructionCount(v.p)
		}
		r.mu.Lock()
		if r.retained+n <= regionInstructionBudget {
			if r.variants == nil {
				r.variants = make(map[*ir.Program][]programVariant)
			}
			r.retained += n
			r.variants[q] = vs
		}
		r.mu.Unlock()
	}
	return vs, err
}
