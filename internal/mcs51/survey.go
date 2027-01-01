package mcs51

import "github.com/addrummond/djnz51/internal/ir"

const surveyWindow = 32

type loopRewrite func(*ir.Program) (*ir.Program, []int)

// Region edits usually leave the relative costs of whole-program rewrites
// close to the baseline. Keep four runner-up windows and widen the search
// if the best probe moves by more than one window.
type regionSurvey struct {
	size     int
	skip     map[string]bool
	reduced  bool
	replay   bool
	families []string
	primary  string
	family   string
	loop     loopRewrite
	direct   int
}

func (r *regionSurvey) close(out Output) bool {
	return fitsFlash(out) && out.size() >= r.size-surveyWindow && out.size() <= r.size+surveyWindow
}

// Large size searches compare several whole-program rewrites. First
// compare complete images with and without single-site inlining.
// Reserve the full exclusion search for at most two linked probes.
func stageSearch(p *ir.Program) bool {
	total, helpers := 0, 0
	calls := map[string]int{}
	for _, f := range p.Funcs {
		if f.HasHotAttribute() || f.Recursion != nil {
			return false
		}
		total += len(f.Code)
		for _, i := range f.Code {
			if i.Op == ir.OpCall {
				calls[i.Name]++
			}
		}
	}
	for _, f := range p.Funcs {
		if calls[f.Name] == 1 && f.Ret == ir.Void && len(f.Params) == 0 && f.Name != "main" {
			helpers++
		}
	}
	return total >= 2048 && helpers >= 16
}

type finalist struct {
	family    string
	loop      loopRewrite
	alternate *Output
	p         *ir.Program
	mappings  [][]int
	pointers  map[string]*compactPointer
}

// Loop expansion uses the direct-memory budget of an unexpanded
// register-allocated build. Price that convention once without sweeping
// all exclusions. Only the placement limit flows into other candidates.
func (m *searchMemo) registerBudget(base Output, trial bool) int {
	f := base.finalist
	all, pcs := inlineExcept(f.p)
	upper := base.Map.StackBase != 0 || base.Map.RAM+base.Map.Stack+2*outlinePasses > 128
	out, _ := m.inlineRound([]string{""}, func(string) (*ir.Program, []int) { return all, pcs }, base, trial, upper, nil, 0, nil)
	return out.Map.Placement.DirectEnd
}

// Survey links omit the exclusion search. Nearby programs can reverse
// order once each has its own inlining, placement and scheduling choices.
// Bound the extra work to one challenger within 32 bytes, in input order.
func (best Output) considerAlternate(other Output) {
	f := best.finalist
	if other.finalist == nil || other.finalist == f || fitsFlash(other) != fitsFlash(best) || other.size() > best.size()+surveyWindow {
		return
	}
	if f.alternate == nil || compareImages(other, *f.alternate) < 0 {
		f.alternate = &other
	}
}

func (m *searchMemo) finishSurvey(out Output, trial bool) Output {
	winner := out.finalist
	var best Output
	if f := out.finalist; f != nil && f.alternate != nil {
		// Neither search uses the other's incumbent. Share the worker
		// budget and immutable roots, then keep the survey winner on a tie.
		m.prepareRoots(f.p, f.alternate.finalist.p)
		var other Output
		m.pair(func() { best = m.finishSearch(out, trial) },
			func() { other = m.finishSearch(*f.alternate, trial) })
		m.roots = nil
		if other.Image != nil && compareImages(other, best) < 0 {
			winner = f.alternate.finalist
			best = other
		}
	} else {
		best = m.finishSearch(out, trial)
	}
	if r := m.regions; r != nil && winner != nil && !r.reduced {
		r.replay = out.finalist.alternate == nil && winner.family != "" && winner.family != "table" && r.size > 0 && winner.family == r.primary
		r.family = winner.family
		r.loop = winner.loop
		r.direct = winner.p.DirectLimit
	}
	return best
}

func (m *searchMemo) finishSearch(best Output, trial bool) Output {
	f := best.finalist
	best.finalist = nil
	if f == nil {
		return m.trySchedule(best, trial)
	}
	if hit := best.probe; hit != nil {
		out, err := hit.rebuild()
		if err != nil || fitsFlash(out) == hit.overflow || len(out.Image) != hit.size {
			return Output{}
		}
		remapMain(out, hit.pcs)
		out.Map.PointerBytes = best.Map.PointerBytes
		out.contributors = best.contributors
		best = out
	}
	primary, alternate := m.explorePaths(f.p, best, trial, nil, true)
	finish := func(candidate Output) Output {
		opt := m.finishStorage(f.p, candidate, trial, nil, nil)
		// Changing placement can invalidate a narrowed pointer even when
		// every object still fits. Keep the verified probe in that case.
		for _, c := range f.pointers {
			if !c.valid(opt.Map) {
				return Output{}
			}
		}
		opt.Map.PointerBytes = best.Map.PointerBytes
		opt.contributors = best.contributors
		for _, pcs := range f.mappings {
			remapMain(opt, pcs)
		}
		return m.trySchedule(opt, trial)
	}
	out := finish(primary)
	if out.Image == nil {
		for _, pcs := range f.mappings {
			remapMain(best, pcs)
		}
		out = m.trySchedule(best, trial)
	}
	if alternate.Image != nil {
		if other := finish(alternate); other.Image != nil && compareImages(other, out) < 0 {
			return other
		}
	}
	return out
}

func (memo *searchMemo) optimizeStorage(q *ir.Program, base Output, trial bool, hot hotSet, fixed map[string]string) Output {
	if len(fixed) == 0 {
		base = memo.explore(q, base, trial, hot)
	}
	return memo.finishStorage(q, base, trial, hot, fixed)
}

func (memo *searchMemo) finishStorage(q *ir.Program, base Output, trial bool, hot hotSet, fixed map[string]string) Output {
	if len(fixed) == 0 {
		base = memo.repack(q, base, trial, hot)
		base = memo.refineLayout(q, base, trial, hot)
	}
	return memo.forwardSlots(q, base, trial, hot, fixed)
}

// Only the winner of a survey needs bytes and source locations. A probe
// represents a successful link. Keep flash fit separate because vector
// holes and reserved ranges can disqualify even a smaller image.
type probe struct {
	measured bool
	overflow bool
	size     int
	rebuild  func() (Output, error)
	pcs      []int
}

func (o Output) size() int {
	if o.probe != nil {
		return o.probe.size
	}
	return len(o.Image)
}

// Price the same folded, inlined representation for each family before
// expanding its loop, pointer and storage alternatives. Failed probes
// remain eligible because another representation may fit.
func (m *searchMemo) screenFamilies(variants []programVariant, budget Output, trial bool) map[string]bool {
	if len(variants) < 4 {
		return nil
	}
	sizes := make([]int, len(variants))
	m.parallel(len(variants), len(variants), func(i int) {
		out, err := buildCandidate(variants[i].p, budget, func(p *ir.Program) (Output, error) {
			p, _ = p.ForwardCallResults()
			p, _ = p.FoldConstants()
			p, _ = inlineExcept(p.BindArguments())
			return m.emitProgram(p, trial, nil, nil)
		})
		if err == nil {
			sizes[i] = out.size()
		}
	})
	best := 0
	for _, n := range sizes {
		if n > 0 && (best == 0 || n < best) {
			best = n
		}
	}
	skip := map[string]bool{}
	for i, v := range variants {
		if v.family != "table" && sizes[i] > best+4*surveyWindow {
			skip[v.family] = true
		}
	}
	return skip
}

// A speed edit with a single clear baseline finalist can start from its
// rewrite and loop choice. Recompute pointer eligibility and placement,
// and widen the search when the linked cost moves outside the window.
func (m *searchMemo) replayRegion(variants []programVariant, trial bool) (Output, bool) {
	r := m.regions
	if len(r.families) != len(variants) {
		return Output{}, false
	}
	for i, v := range variants {
		if r.families[i] != v.family {
			return Output{}, false
		}
	}
	for _, v := range variants {
		if v.family != r.family {
			continue
		}
		p := *v.p
		p.DirectLimit = r.direct
		q := &p
		var pcs []int
		if r.loop != nil {
			q, pcs = r.loop(q)
			if q == &p {
				return Output{}, false
			}
		}
		out, err := m.measurePointerSlots(q, trial, nil, nil)
		if err != nil || out.finalist == nil || !r.close(out) {
			return Output{}, false
		}
		out.finalist.family = r.family
		out.finalist.loop = r.loop
		remapMain(out, pcs)
		remapMain(out, p.MainMapping)
		out.contributors = p.Contributors
		r.reduced = true
		return out, true
	}
	return Output{}, false
}
