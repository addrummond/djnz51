package mcs51

import (
	"cmp"
	"maps"
	"slices"
	"sync"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// Start with every eligible helper inlined. Each round tries keeping
// one more helper out of line. Retain the best strict improvement and
// stop when no further exclusion helps. The initial layouts remain
// candidates throughout, including when a stack reservation fails.
func (memo *searchMemo) explore(p *ir.Program, best Output, trial bool, hot hotSet) Output {
	out, _ := memo.explorePaths(p, best, trial, hot, false)
	return out
}

func (memo *searchMemo) explorePaths(p *ir.Program, best Output, trial bool, hot hotSet, branch bool) (Output, Output) {
	var cache spliceCache
	if memo != nil {
		cache = make(spliceCache)
		if memo.roots == nil {
			memo.prepareRoots(p)
			defer func() { memo.roots = nil }()
		}
	}
	splices := planSplices(p)
	all, allPC := splices.apply(cache, cache != nil, hot...)
	keep := slices.Clone(hot)
	variant := func(name string) (*ir.Program, []int) {
		if name == "" {
			return all, allPC
		}
		return splices.apply(cache, false, append(slices.Clip(keep), name)...)
	}
	names := inlineChoices(p, all)
	// Keep the stack in direct RAM when the baseline has ample room.
	upper := best.Map.StackBase != 0 || best.Map.RAM+best.Map.Stack+2*outlinePasses > 128
	program := memo.roundProgram(p, trial, upper, hot)
	initial := best
	var choices []string
	var second int
	if branch {
		choices = slices.Clone(names)
	}
	for len(names) > 0 {
		var runner *inlineSurvey
		if branch || memo != nil && memo.sampleFallback {
			runner = memo.sampleRound(p, names, hot, branch && names[0] == "")
		}
		if branch {
			runner = memo.screenInline(p, names, best, runner)
		}
		key, first := memo.roundHint(names, keep)
		next, winner := memo.searchRound(program, keep, names, variant, best, trial, upper, hot, first, runner)
		if branch && names[0] == "" {
			second = runner.second
		}
		if memo != nil && winner >= 0 {
			memo.scores.record(key, winner)
		}
		best = next
		if winner < 0 || names[winner] == "" {
			break
		}
		keep = append(keep, names[winner])
		names = slices.Delete(names, winner, winner+1)
		if len(names) > 0 && names[0] == "" {
			names = names[1:]
		}
	}
	if second <= 0 || len(keep) == 0 || slices.Contains(keep, choices[second]) {
		return best, Output{}
	}

	// Replay the greedy exclusions with the runner-up in first place.
	// Keep the best prefix, then allow just one new exclusion round.
	path := slices.Clone(keep)
	path[0] = choices[second]
	keep = nil
	var prefix int
	alt := initial
	for _, name := range path {
		next, winner := memo.inlineRound([]string{name}, variant, alt, trial, upper, hot, 0, nil)
		keep = append(keep, name)
		if winner >= 0 {
			alt = next
			prefix = len(keep)
		}
	}
	if prefix == 0 {
		return best, Output{}
	}
	keep = keep[:prefix]
	remaining := slices.DeleteFunc(choices[1:], func(n string) bool { return slices.Contains(keep, n) })
	if len(remaining) > 0 {
		_, first := memo.roundHint(remaining, keep)
		alt, _ = memo.searchRound(program, keep, remaining, variant, alt, trial, upper, hot, first, memo.sampleRound(p, remaining, hot, false))
	}
	return best, alt
}

func inlineChoices(p, all *ir.Program) []string {
	kept := map[string]bool{}
	for _, f := range all.Funcs {
		kept[f.Name] = true
	}
	names := []string{""} // Fully inlined candidate, evaluated only in round one.
	for _, f := range p.Funcs {
		if !kept[f.Name] {
			names = append(names, f.Name)
		}
	}
	return names
}

func (memo *searchMemo) inlineRound(names []string, variant func(string) (*ir.Program, []int), best Output, trial, upper bool, hot hotSet, first int, runner *inlineSurvey) (Output, int) {
	return memo.priceRound(names, variant, best, trial, upper, hot, first, runner, len(names) > 1)
}

func (memo *searchMemo) priceRound(names []string, variant func(string) (*ir.Program, []int), initial Output, trial, upper bool, hot hotSet, first int, runner *inlineSurvey, measure bool) (Output, int) {
	best := initial
	var sizes []int
	if runner != nil {
		sizes = make([]int, len(names))
	}
	var mu sync.Mutex
	winner := -1
	var chosen *ir.Program
	var mapping []int
	all, _ := variant("")
	workers := searchParallelism(irInstructionCount(all))
	test := func(index int) {
		name := names[index]
		limit := 0
		if memo != nil {
			mu.Lock()
			limit = candidateLimit(best, index, winner)
			if sizes != nil && limit > 0 {
				limit = best.size() + inlineSlack + 1
			}
			mu.Unlock()
		}
		source, pcs := variant(name)
		q, borrowed := borrowInputs(source)
		// Budget one extra return address per outlining pass. The final
		// control flow check also covers nested calls down different paths.
		// The grouping test also inspects the last occupied address.
		price := measure && (name != "" || runner == nil || len(runner.deferred) == 0)
		out, err := memo.emitTrial(q, trial, nil, hot, upper, borrowed, 2*outlinePasses, true, limit, bankPlan{}, price)
		if err != nil {
			if sizes != nil && err != errNoGain {
				sizes[index] = -1
			}
			return
		}
		if out.probe == nil {
			recordInline(out, source, pcs)
		}
		if sizes != nil {
			sizes[index] = -1
			if fitsFlash(out) {
				sizes[index] = out.size()
			}
		}
		mu.Lock()
		defer mu.Unlock()
		// Resolve ties in source order, independent of worker scheduling.
		if c := compareImages(out, best); c < 0 || c == 0 && index < winner {
			best, winner = out, index
			chosen, mapping = source, pcs
		}
	}
	if runner != nil && runner.shortlist != nil {
		memo.parallel(len(runner.shortlist), workers, func(i int) { test(runner.shortlist[i]) })
		if memo.stats != nil {
			memo.stats.roundSkips.Add(int64(len(names) - len(runner.shortlist)))
		}
	} else if runner != nil && len(runner.deferred) > 0 {
		// The first round needs a linked baseline. Later rounds already
		// have the previous winner, and index zero is a real exclusion.
		baseline := -1
		challengers := sizes
		if names[0] == "" {
			test(0)
			baseline = 0
			challengers = sizes[1:]
		}
		memo.parallel(len(runner.sample), workers, func(i int) { test(runner.sample[i]) })
		if winner != baseline || !clearInlineWin(challengers, best) {
			// Finish the round with original indices for ties and the runner-up.
			memo.parallel(len(runner.deferred), workers, func(i int) { test(runner.deferred[i]) })
		} else if memo != nil && memo.stats != nil {
			memo.stats.roundSkips.Add(int64(len(runner.deferred)))
		}
	} else {
		memo.parallel(len(names), workers, func(pos int) {
			index := pos
			if pos == 0 {
				index = first
			} else if pos <= first {
				index--
			}
			test(index)
		})
	}
	// Nested helpers need a conservative stack reservation. Retry the
	// winning inlining choice with the ordinary stack and no extra calls.
	if winner >= 0 {
		source, pcs := chosen, mapping
		// Both links start from the winning source. Compare the ordinary
		// stack only after the measured winner has been verified.
		var out Output
		var err error
		ordinary := func() {
			q, borrowed := borrowInputs(source)
			out, err = memo.emitCandidate(q, trial, nil, hot, false, borrowed, 0, true, 0)
		}
		if hit := best.probe; hit != nil {
			var linked Output
			var fail error
			memo.pair(ordinary, func() { linked, fail = hit.rebuild() })
			if fail != nil || compareImages(linked, best) != 0 {
				return memo.priceRound(names, variant, initial, trial, upper, hot, first, runner, false)
			}
			recordInline(linked, source, pcs)
			best = linked
		} else {
			ordinary()
		}
		if c := compareImages(out, best); err == nil && (c < 0 || c == 0 && out.Map.Stack < best.Map.Stack) {
			recordInline(out, source, pcs)
			best = out
		}
	}
	if runner != nil && names[0] == "" {
		runner.second = nearExclusion(sizes, winner, best.size())
	}
	return best, winner
}

// Index zero is the fully inlined image and cannot seed an exclusion path.
// Resolve equal sizes in source order regardless of completion order.
const inlineSlack = 2

func nearExclusion(sizes []int, winner, best int) int {
	if winner <= 0 {
		return 0
	}
	second := 0
	for i, size := range sizes {
		if i > 0 && i != winner && size >= best && size <= best+inlineSlack && (second == 0 || size < sizes[second]) {
			second = i
		}
	}
	return second
}

// Gaps between vectors count against flash even when they contain no data.
func compareImages(candidate, best Output) int {
	if best.Image == nil && best.probe == nil {
		return -1
	}
	if fits := fitsFlash(candidate); fits != fitsFlash(best) {
		if fits {
			return -1
		}
		return 1
	}
	return cmp.Compare(candidate.size(), best.size())
}

// Avoid sorting the entire address map for each candidate comparison.
// CheckFlash builds detailed range diagnostics for the final image.
func fitsFlash(out Output) bool {
	if out.probe != nil {
		return !out.probe.overflow
	}
	if out.imageEnd != 0 {
		if out.imageEnd <= out.Map.flashCeiling() {
			return true
		}
		// A reservation below the last byte might fit in a vector gap.
		return out.imageEnd <= out.Map.Device().FlashBytes && out.checkFixedCode() == nil
	}
	if len(out.Map.FixedCode) != 0 && out.checkFixedCode() != nil {
		return false
	}
	limit := uint32(out.Map.Device().FlashBytes)
	for addr := range out.Image {
		if addr >= limit {
			return false
		}
	}
	return true
}

// A fitting incumbent only improves during the search. An older snapshot
// can cost extra work, but cannot exclude a winner. Preserve equal sizes
// for earlier source indices. An oversized image is never a safe bound.
func candidateLimit(best Output, index, winner int) int {
	if best.Image == nil && best.probe == nil || !fitsFlash(best) {
		return 0
	}
	if index < winner {
		return best.size() + 1
	}
	return best.size()
}

// The placement cost model counts accesses, but moving an indexed
// array out of DATA can save direct instructions on many smaller objects.
// Price each eviction on the winning call graph using actual linked bytes.
func (memo *searchMemo) repack(p *ir.Program, best Output, trial bool, hot hotSet) Output {
	if best.Image == nil || len(hot) != 0 || slices.ContainsFunc(p.Funcs, func(f ir.Func) bool {
		return f.AccessWeight > 1 || slices.ContainsFunc(f.Code, func(i ir.Inst) bool { return i.Region != nil && i.Region.Memory })
	}) {
		return best
	}
	loc := best.Map.Placement.Locations
	spilled := false
	for _, g := range p.Globals {
		if s := loc[g.Name].Space; s == place.IDATA || s == place.XDATA {
			spilled = true
			break
		}
	}
	flags := bitCandidates(p)
	if !spilled && len(flags) == 0 {
		return best
	}
	var keep []string
	for _, f := range p.Funcs {
		if _, ok := best.Map.Frames[f.Name]; ok {
			keep = append(keep, f.Name)
		}
	}
	source, pcs := inlineExcept(p, keep...)
	q, borrowed := borrowInputs(source)
	measure := func(v *ir.Program) bool {
		out, err := memo.emitCandidate(v, trial, nil, hot, best.Map.StackBase != 0, borrowed, best.Map.HelperStack, true, candidateLimit(best, 0, -1))
		if err != nil || compareImages(out, best) >= 0 {
			return false
		}
		out.Map.RAMRegions = best.Map.RAMRegions
		recordInline(out, source, pcs)
		best = out
		return true
	}
	if spilled {
		for _, o := range p.Objects {
			if !o.Array || o.Size < 2 || p.RAMRegions[o.Name] != "" || loc[o.Name].Space != place.DATA {
				continue
			}
			v := *q
			v.RAMRegions = map[string]string{}
			maps.Copy(v.RAMRegions, p.RAMRegions)
			v.RAMRegions[o.Name] = "IDATA"
			if measure(&v) {
				q = &v
			}
		}
	}
	if len(flags) > 0 {
		v := *q
		v.Bools = flags
		maps.Copy(v.Bools, p.Bools)
		measure(&v)
	}
	return best
}

// Only use a bit for an ordinary byte if all its stores are proven
// zero or one. The enum's declared range alone is insufficient.
func bitCandidates(p *ir.Program) map[string]bool {
	var bounds map[string]bound
	var flags map[string]bool
	for _, g := range p.Globals {
		if g.Type != ir.Byte || g.Volatile || p.Bools[g.Name] || p.RAMRegions[g.Name] != "" {
			continue
		}
		if bounds == nil {
			bounds = scalarBounds(p)
		}
		if b, ok := bounds[g.Name]; ok && b <= 1 {
			if flags == nil {
				flags = map[string]bool{}
			}
			flags[g.Name] = true
		}
	}
	for _, o := range p.Objects {
		for _, name := range o.Members {
			delete(flags, name)
		}
	}
	return flags
}

// Longer temporary lifetimes can increase register pressure. Price the
// actual linked result on the winning call graph, trying just the spilled
// scalars separately so a costly unrelated rewrite cannot hide a saving.
func (memo *searchMemo) forwardSlots(p *ir.Program, best Output, trial bool, hot hotSet, fixed map[string]string) Output {
	if len(hot) != 0 {
		return best
	}
	var keep []string
	for _, f := range p.Funcs {
		if _, ok := best.Map.Frames[f.Name]; ok {
			keep = append(keep, f.Name)
		}
	}
	source, pcs := inlineExcept(p, keep...)
	upper, extra := best.Map.StackBase != 0, best.Map.HelperStack
	var banks bankPlan
	if best.schedule != nil {
		banks = best.schedule.banks
	}
	type alternative struct {
		program *ir.Program
		mapping []int
		out     Output
		err     error
	}
	var variants []alternative
	try := func(v *ir.Program, mapping []int) {
		if v != source {
			variants = append(variants, alternative{program: v, mapping: mapping})
		}
	}
	if len(fixed) == 0 {
		loc := best.Map.Placement.Locations
		if best.Map.Placement.ExternalEnd > 0 || best.Map.Placement.IndirectEnd > 128 {
			try(source.ForwardScalars(func(n string) bool { return loc[n].Space == place.XDATA || loc[n].Space == place.IDATA }))
		}
		try(source.ForwardScalars(nil))
		try(source.ForwardPrivateValues())
	}
	try(source.ReuseValues())
	// All alternatives start from the original graph and placement. An
	// earlier winner can only tighten this cutoff. Reduce results in
	// declaration order so a tie always retains the first candidate.
	limit := candidateLimit(best, 0, -1)
	memo.parallel(len(variants), len(variants), func(i int) {
		v := &variants[i]
		q, borrowed := borrowInputs(v.program)
		v.out, v.err = memo.emitBanked(q, trial, fixed, nil, upper, borrowed, extra, len(fixed) == 0, limit, banks)
	})
	for _, v := range variants {
		if v.err == nil && compareImages(v.out, best) < 0 {
			recordInline(v.out, v.program, v.mapping)
			remapMain(v.out, pcs)
			best = v.out
		}
	}
	return best
}
