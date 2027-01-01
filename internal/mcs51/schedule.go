package mcs51

import (
	"sync"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// Keep the winning graph until the last size comparison. Rebuild with a
// separate memo so ordinary layout cache entries and speed trials stay
// independent of scheduling.
type schedulePlan struct {
	rankRegisters  bool
	wordArithmetic bool
	source         *ir.Program
	program        *ir.Program
	upper          bool
	borrowed       borrowedParams
	banks          bankPlan
	mappings       [][]int
}

// Keep the graph before caller-frame borrowing. Splitting a callee can
// change which parameters may safely borrow their callers' storage.
func recordInline(out Output, source *ir.Program, pcs []int) {
	if plan := out.schedule; plan != nil {
		graph := *plan.program
		graph.Funcs = source.Funcs
		plan.source = &graph
	}
	remapMain(out, pcs)
}

// Price splits only on the winning graph. Always keep the fully scheduled
// original in contention, since scheduling can change the size ordering.
func (memo *searchMemo) trySchedule(base Output, trial bool) Output {
	plan := base.schedule
	if plan == nil || plan.source == nil || base.Map.Speed != nil || len(base.Map.Recursion) != 0 {
		return memo.scheduleImage(base, trial)
	}
	var best Output
	// Split trials compare against the unscheduled graph. Once they
	// finish, their winner can be scheduled while the original graph
	// is still being priced on another worker.
	var original, wg sync.WaitGroup
	schedule := func() { best = memo.scheduleImage(base, trial) }
	if !memo.fork(&original, schedule) {
		schedule()
	}

	// Stream candidates into the shared budget. When it fills, evaluate
	// the current split here before producing another program.
	var mu sync.Mutex
	split, winner, next := base, -1, 0
	plan.source.SplitTrials(func(build func() *ir.Program) {
		index := next
		next++
		try := func() {
			p := build()
			if p == nil {
				return
			}
			q, borrowed := borrowInputs(p)
			mu.Lock()
			limit := candidateLimit(split, index, winner)
			mu.Unlock()
			opt, err := memo.emitBanked(q, trial, nil, nil, plan.upper, borrowed, base.Map.HelperStack, true, limit, plan.banks)
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if c := compareImages(opt, split); c > 0 || c == 0 && index >= winner {
				return
			}
			remapMain(opt, p.MainMapping)
			for _, pcs := range plan.mappings {
				remapMain(opt, pcs)
			}
			opt.contributors = base.contributors
			opt.Map.PointerBytes = base.Map.PointerBytes
			opt.Map.RAMRegions = base.Map.RAMRegions
			split, winner = opt, index
		}
		if !memo.fork(&wg, try) {
			try()
		}
	})
	wg.Wait()
	changed := split.schedule != plan
	if changed {
		split = memo.scheduleImage(split, trial)
	}
	original.Wait()
	if changed && compareImages(split, best) < 0 {
		return split
	}
	return best
}

func (memo *searchMemo) scheduleImage(best Output, trial bool) Output {
	plan := best.schedule
	best.schedule = nil
	if plan == nil || best.Map.Speed != nil {
		return best
	}
	var uses bankOptions
	var ordinary windowTrial

	// Reorder promotions only on the winning graph. Different register
	// choices can break sharing even when individual instructions shrink.
	ranked := *plan
	ranked.rankRegisters = true
	// Ranking is independent of the bank opportunities collected by the
	// ordinary pass. Start it while that pass prepares the window trial.
	var promoted Output
	var wg sync.WaitGroup
	rank := func() { promoted = memo.scheduleVariant(best, trial, &ranked, plan.wordArithmetic, nil, nil) }
	concurrent := memo.fork(&wg, rank)
	var results []Output
	alternatives := func() { results = memo.scheduleAlternatives(best, trial, plan, uses, &ordinary) }
	ordinary.startWhenReady(memo, &wg, alternatives)
	out := memo.scheduleWithWindow(best, trial, plan, plan.wordArithmetic, &uses, nil, &ordinary)
	if !concurrent {
		rank()
	}
	ordinary.complete(alternatives)
	wg.Wait()
	if compareImages(promoted, out) < 0 {
		out = promoted
	}
	for _, alt := range results {
		if compareImages(alt, out) < 0 {
			out = alt
		}
	}
	return out
}

func (memo *searchMemo) scheduleAlternatives(best Output, trial bool, plan *schedulePlan, uses bankOptions, ordinary *windowTrial) []Output {
	// All trials start from the same graph. Compare results in the
	// original preference order, independent of worker completion.
	type variant struct {
		plan            *schedulePlan
		deferArithmetic bool
		use             *bankOptions
	}
	var variants []variant
	if plan.wordArithmetic {
		variants = append(variants, variant{plan, false, nil})
	}
	try := func(option bankOptions) {
		variants = append(variants, variant{plan, plan.wordArithmetic, &option})
	}
	slotsIndex, windowIndex, bothIndex := -1, -1, -1
	if len(uses.slots) > 0 {
		slotsIndex = len(variants)
		try(bankOptions{slots: uses.slots})
	}
	if uses.windows {
		windowIndex = len(variants)
		try(bankOptions{windows: true})
		if len(uses.slots) > 0 {
			bothIndex = len(variants)
			try(bankOptions{slots: uses.slots, windows: true})
		}
	}
	if uses.first != "" {
		try(bankOptions{windows: true, first: uses.first})
		if len(uses.slots) > 0 {
			try(bankOptions{slots: uses.slots, windows: true, first: uses.first})
		}
	}
	// Shorter arithmetic and moving DATA into idle interrupt registers
	// can both help the same graph. Try one combined layout, keeping the
	// ordinary object order and rechecking register conflicts after lowering.
	if plan.wordArithmetic && len(uses.slots) > 0 {
		use := &bankOptions{slots: uses.slots, windows: uses.windows}
		variants = append(variants, variant{plan, false, use})
	}
	results := make([]Output, len(variants))
	memo.parallel(len(variants), len(variants), func(i int) {
		v := variants[i]
		switch {
		case i == windowIndex:
			results[i] = memo.scheduleWithWindow(best, trial, v.plan, v.deferArithmetic, nil, v.use, ordinary)
		case i == bothIndex:
			// The slots trial below fills both results in preference order.
		case i == slotsIndex && bothIndex >= 0:
			var slots windowTrial
			var pair sync.WaitGroup
			both := func() {
				results[bothIndex] = memo.scheduleWithWindow(best, trial, v.plan, v.deferArithmetic, nil, variants[bothIndex].use, &slots)
			}
			slots.startWhenReady(memo, &pair, both)
			results[i] = memo.scheduleWithWindow(best, trial, v.plan, v.deferArithmetic, nil, v.use, &slots)
			slots.complete(both)
			pair.Wait()
		default:
			results[i] = memo.scheduleVariant(best, trial, v.plan, v.deferArithmetic, nil, v.use)
		}
	})
	return results
}

// A paired search can start once bank choices and the private instruction
// copy are available. A failed placement or a full worker budget leaves
// the work to the caller after the original trial.
type windowTrial struct {
	link    windowLink
	ready   func()
	started bool
}

func (w *windowTrial) startWhenReady(m *searchMemo, wg *sync.WaitGroup, work func()) {
	w.ready = func() { w.started = m.fork(wg, work) }
}

func (w *windowTrial) complete(work func()) {
	if !w.started {
		work()
	}
}

// A one-shot continuation belongs to one graph and one placement only.
// Changing object order, arithmetic or promotion ranking requires a fresh trial.
type windowLink func(*searchMemo) (Output, error)

func (memo *searchMemo) scheduleVariant(best Output, trial bool, plan *schedulePlan, deferWordArithmetic bool, collect, use *bankOptions) Output {
	return memo.scheduleWithWindow(best, trial, plan, deferWordArithmetic, collect, use, nil)
}

func (memo *searchMemo) scheduleWithWindow(best Output, trial bool, plan *schedulePlan, deferWordArithmetic bool, collect, use *bankOptions, window *windowTrial) Output {
	final := &searchMemo{
		parent: memo, collectBanks: collect, bankUse: use, schedule: true,
		rankRegisters: plan.rankRegisters, deferWordArithmetic: deferWordArithmetic,
		repriceArithmetic: use != nil || plan.wordArithmetic && !deferWordArithmetic,
	}
	if memo != nil {
		final.stats = memo.stats
		final.outlines = memo.outlines
		final.target, final.listing = memo.target, memo.listing
	}
	// The combined layout gets only the normal page search.
	final.refineScheduled = !(use != nil && plan.wordArithmetic && !deferWordArithmetic)
	var opt Output
	var err error
	if window != nil && window.link != nil {
		link := window.link
		window.link = nil
		opt, err = link(final)
	} else {
		if window != nil && (use == nil || !use.windows) {
			final.windowLink = window
		}
		opt, err = final.emitBanked(plan.program, trial, nil, nil, plan.upper, plan.borrowed, best.Map.HelperStack, true, 0, plan.banks)
	}
	if err != nil {
		return best
	}
	if use != nil {
		// A different frame limit can make the allocator retry. Keep compact
		// pointer assumptions and reject any new spills from that retry.
		if opt.Map.Placement.DirectEnd > best.Map.Placement.DirectEnd || opt.Map.Placement.ExternalEnd > best.Map.Placement.ExternalEnd || opt.Map.Placement.IndirectEnd > best.Map.Placement.IndirectEnd {
			return best
		}
		for name, loc := range best.Map.Placement.Locations {
			if next := opt.Map.Placement.Locations[name]; next.Space != loc.Space || loc.Space == place.XDATA && next.Address != loc.Address {
				return best
			}
		}
	}
	if compareImages(opt, best) >= 0 {
		return best
	}
	for _, pcs := range plan.mappings {
		remapMain(opt, pcs)
	}
	opt.contributors = best.contributors
	opt.Map.PointerBytes = best.Map.PointerBytes
	opt.Map.RAMRegions = best.Map.RAMRegions
	opt.Map.Recursion = best.Map.Recursion
	return opt
}

type scheduleOp struct {
	id          uint32
	size        uint32
	read, write byteSet
}

// Schedule before register bank relocation, when direct addresses 0..7
// and R0..R7 denote the same bytes. An empty write set is a barrier.
// Only implicit ACC and flag accesses are movable among the SFRs.
// Treat all arithmetic flags as one resource. Parity follows ACC.
func scheduleEffects(n node, safe byteSet) (r, w byteSet) {
	if n.kind != instructionNode || n.label != "" || n.inline() != nil || n.trap() != "" {
		return
	}
	for _, x := range n.args[:directArgs(n)] {
		if x >= 128 || !safe.has(x) {
			return
		}
	}
	const flags = 0xd0
	switch n.op {
	case opMOVRA, opMOVDA:
		r.include(acc)
		w.include(n.args[0])
	case opMOVAR, opMOVAD:
		r.include(n.args[0])
		w.include(acc)
	case opMOVRI, opMOVDI:
		w.include(n.args[0])
	case opMOVRD, opMOVDR, opMOVDD:
		r.include(n.args[1])
		w.include(n.args[0])
	case opMOVAI, opCLR_A:
		w.include(acc)
	case opINCR, opDECR, opINC, opDEC:
		w.include(n.args[0])
		r.include(n.args[0])
	case opINCA, opDECA, opRL_A, opRR_A, opSWAP_A, opCPL_A, opANLI, opORLI, opXRLI:
		w.include(acc)
		r.include(acc)
	case opANL, opORL, opXRL, opANLR, opORLR, opXRLR:
		w.include(acc)
		r.include(acc)
		r.include(n.args[0])
	case opADD, opADDC, opSUBB, opADDR, opADDCR, opSUBBR:
		r.include(n.args[0])
		fallthrough
	case opADDI, opADDCI, opSUBBI, opRLC, opRRC:
		r.include(acc)
		w.include(acc)
		w.include(flags)
		r.include(flags)
	case opCLR, opCPLC:
		w.include(flags)
		r.include(flags)
	default:
		return
	}
	return r, w
}

func independent(a, b scheduleOp) bool {
	if a.write == (byteSet{}) || b.write == (byteSet{}) {
		return false
	}
	for j := range a.write {
		if a.write[j]&(b.read[j]|b.write[j]) != 0 || b.write[j]&a.read[j] != 0 {
			return false
		}
	}
	return true
}

// Score repeated strings of whole instructions. Four bytes is the
// outliner's shortest prefix. Bound the lookahead independently of
// function size, including in long straight-line initialization code.
type scheduleKey [6]uint32

// Ordinary 8051 encodings fit in three bytes. Prefix with a sentinel to
// distinguish leading zeros. Longer keys (including symbolic transfers)
// use disjoint IDs local to this scheduling run.
func scheduleID(key string, long map[string]uint32) uint32 {
	if len(key) == 0 {
		return 0
	}
	if len(key) <= 3 {
		id := uint32(1)
		for j := 0; j < len(key); j++ {
			id = id<<8 | uint32(key[j])
		}
		return id
	}
	if id := long[key]; id != 0 {
		return id
	}
	id := 1<<31 | uint32(len(long))
	long[key] = id
	return id
}

// Retain the index of each current window. Probing an insertion only
// needs to hash the new ordering. Removing the old windows, scoring them
// against the remainder and restoring them all use the dense counts.
type scheduleCounts struct {
	ids    map[scheduleKey]int
	totals []int
	starts []scheduleWindows
}

type scheduleWindows struct {
	n     int
	items [len(scheduleKey{}) - 1]struct{ id, size int }
}

func (counts *scheduleCounts) reset(ops []scheduleOp) {
	clear(counts.ids)
	counts.totals = append(counts.totals[:0], 0) // ID zero means absent.
	resizeScratch(&counts.starts, len(ops))
	counts.scan(ops, counts.starts, true)
}

// A committed order replaces all indexed windows in the range. During
// a probe, missing strings cannot score and need no new table entries.
func (counts *scheduleCounts) scan(ops []scheduleOp, starts []scheduleWindows, commit bool) int {
	total := 0
	for i := range starts {
		w := &starts[i]
		if commit {
			w.n = 0
		}
		var key scheduleKey
		size := 0
		for j := i; j < min(len(ops), i+len(key)); j++ {
			op := &ops[j]
			if op.id == 0 {
				break
			}
			key[j-i] = op.id
			size += int(op.size)
			if j == i || size < 4 {
				continue
			}
			id := counts.ids[key]
			if commit {
				if id == 0 {
					id = len(counts.totals)
					counts.ids[key] = id
					counts.totals = append(counts.totals, 0)
				}
				counts.totals[id]++
				w.items[w.n].id, w.items[w.n].size = id, size
				w.n++
			} else if counts.totals[id] > 0 {
				total += size
			}
		}
	}
	return total
}

func (counts *scheduleCounts) adjust(starts []scheduleWindows, delta int) {
	for i := range starts {
		w := &starts[i]
		for _, item := range w.items[:w.n] {
			counts.totals[item.id] += delta
		}
	}
}

func (counts *scheduleCounts) score(starts []scheduleWindows) int {
	total := 0
	for i := range starts {
		w := &starts[i]
		for _, item := range w.items[:w.n] {
			if counts.totals[item.id] > 0 {
				total += item.size
			}
		}
	}
	return total
}

// Exclude every start in the original scoring range, even if a shorter
// prefix at that start ends before the first affected instruction.
func (counts *scheduleCounts) improve(ops []scheduleOp, i, d int) int {
	best, gain := i, 0
	for j := i + d; j >= 0 && j < len(ops) && max(j-i, i-j) <= 8 && independent(ops[i], ops[j]); j += d {
		lo := max(0, min(i, j)-len(scheduleKey{})+1)
		starts := counts.starts[lo : max(i, j)+1]
		counts.adjust(starts, -1)
		before := counts.score(starts)
		moveOp(ops, i, j)
		after := counts.scan(ops[lo:], starts, false)
		moveOp(ops, j, i)
		counts.adjust(starts, 1)
		if after-before > gain {
			best, gain = j, after-before
		}
	}
	if best != i {
		lo := max(0, min(i, best)-len(scheduleKey{})+1)
		starts := counts.starts[lo : max(i, best)+1]
		counts.adjust(starts, -1)
		moveOp(ops, i, best)
		counts.scan(ops[lo:], starts, true)
	}
	return best
}

func moveOp(ops []scheduleOp, i, j int) {
	op := ops[i]
	if j > i {
		copy(ops[i:j], ops[i+1:j+1])
	} else {
		copy(ops[j+1:i+1], ops[j:i])
	}
	ops[j] = op
}

// Window keys and dependence masks contain no assembly references.
type scheduleScratch struct {
	ops    []scheduleOp
	at     []int
	counts scheduleCounts
	peak   int
}

var scheduleBuffers = sync.Pool{New: func() any { return &scheduleScratch{counts: scheduleCounts{ids: make(map[scheduleKey]int)}} }}

func scheduleSharing(a *Asm, eligible map[string]bool, safe byteSet) bool {
	if !peepholeAllowed(a) {
		return false
	}
	targets := targetSets.Get().(map[string]bool)
	defer releaseTargets(targets)
	for _, n := range a.nodes {
		if n.kind == instructionNode && n.label != "" {
			targets[n.label] = true
		}
	}
	changed := removeFallthroughClears(a, targets)
	// Reserve the high bit for the symbolic ID namespace.
	if len(a.nodes) > 1<<31-1 {
		return changed
	}
	var scratch *scheduleScratch
	if a.owner != nil {
		scratch = reuseBuffer(a.owner, &a.owner.schedules)
	}
	if scratch == nil {
		scratch = scheduleBuffers.Get().(*scheduleScratch)
	}
	ops, at, counts := scratch.ops[:0], scratch.at[:0], &scratch.counts
	ids := map[string]uint32{}
	end := ""
	for j, n := range a.nodes {
		if n.kind == labelNode {
			if eligible[n.label] {
				end = "@end." + n.label
			} else if n.label == end {
				end = ""
			} else if sourceMarker(n.label, targets, eligible) {
				continue
			}
		}
		if end == "" {
			continue
		}
		r, w := scheduleEffects(n, safe)
		var buf instructionBuffer
		var id uint32
		if b := buf.outlineBytes(n); b != nil {
			id = scheduleID(string(b), ids)
		} else if n.op == opLCALL || n.op == opJMP || n.op == opRET {
			id = scheduleID(n.op.String()+n.label, ids)
		}
		ops = append(ops, scheduleOp{id, uint32(instrSize(n)), r, w})
		at = append(at, j)
	}

	counts.reset(ops)
	for pass := range 2 {
		for idx := range ops {
			i := idx
			if pass == 1 {
				i = len(ops) - 1 - idx
			}
			for _, d := range []int{1, -1} {
				j := counts.improve(ops, i, d)
				if j == i {
					continue
				}
				// Move source attribution with each instruction while leaving
				// non-target source labels in the stream for the debugger.
				for k := i; k != j; k += d {
					l, r := at[k], at[k+d]
					a.nodes[l], a.nodes[r] = a.nodes[r], a.nodes[l]
				}
				changed = true
				break
			}
		}
	}
	if cap(ops) <= 32768 && len(counts.ids) <= 1<<17 {
		scratch.ops, scratch.at = ops, at
		if a.owner == nil {
			scheduleBuffers.Put(scratch)
		} else {
			// Charge the high-water mark of the window map even after a
			// smaller trial clears it. The keys hold only instruction IDs.
			scratch.peak = max(scratch.peak, len(counts.ids))
			size := 72*cap(ops) + 8*cap(at) + 88*cap(counts.starts) + 8*cap(counts.totals) + 64*scratch.peak
			retainBuffer(a.owner, &a.owner.schedules, scratch, size)
		}
	}
	return changed
}
