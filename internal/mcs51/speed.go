package mcs51

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/addrummond/djnz51/internal/ir"
)

// SpeedReport compares whole-image sizes. Cycle estimates belong to each
// changed instruction sequence, since different control paths visit a site
// different numbers of times.
type SpeedReport struct {
	Function, Decision             string
	DefaultBytes, Bytes, ByteDelta int
	Sites                          []ShiftCost
	Weights                        map[string]int
	DefaultScore, Score            int64
	Changes                        []ir.SpeedSite
	Budgets, Spent                 map[string]int `json:",omitempty"`
	Functions                      *SpeedReport   `json:",omitempty"`
}

// ShiftCost counts target timing units per execution at Address.
type ShiftCost struct {
	Function                          string
	Address, Shift                    int
	DefaultCycles, Cycles, CycleDelta int
}

type hotSet []string

func (h hotSet) has(name string) bool { return slices.Contains(h, name) }

type speedOption struct {
	site  ir.SpeedSite
	local bool
	gain  int64
	bytes int
}

func betterSpeed(a, b speedOption) bool {
	if (a.bytes <= 0) != (b.bytes <= 0) {
		return a.bytes <= 0
	}
	return float64(a.gain)/float64(max(1, a.bytes)) > float64(b.gain)/float64(max(1, b.bytes))
}

// Apply edits in descending PC order, then expand loops containing any
// newly inlined operations. Preserve original main labels for debuggers.
func speedProgram(p *ir.Program, choices []ir.SpeedSite) (*ir.Program, hotSet, []int) {
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	var keep hotSet
	edits := slices.Clone(choices)
	slices.SortStableFunc(edits, func(a, b ir.SpeedSite) int {
		if a.Trips > 0 && b.Trips == 0 {
			return 1
		}
		if b.Trips > 0 && a.Trips == 0 {
			return -1
		}
		return b.PC - a.PC
	})
	current := &q
	var mainPC []int
	for j, edit := range edits {
		if edit.Region != "" && (edit.Kind == "local code" || edit.Kind == "memory") {
			for idx, f := range current.Funcs {
				if f.Name != edit.Function {
					continue
				}
				code := slices.Clone(f.Code)
				var selected *ir.SpeedRegion
				for k, i := range code {
					if i.Region == nil || i.Region.Key != edit.Region {
						continue
					}
					if selected == nil {
						r := *i.Region
						r.Local = r.Local || edit.Kind == "local code"
						r.Memory = r.Memory || edit.Kind == "memory"
						selected = &r
					}
					code[k].Region = selected
				}
				current.Funcs[idx].Code = code
			}
			continue
		}
		switch edit.Kind {
		case "local code":
			keep = append(keep, edit.Function)
		case "memory":
			for i, f := range current.Funcs {
				if f.Name == edit.Function {
					current.Funcs[i].AccessWeight = 1 << uint(2*f.Hot)
				}
			}
		default:
			next, pcs := current.ApplySpeed(edit)
			if next == nil {
				return nil, nil, nil
			}
			current = next
			if pcs == nil {
				continue
			}
			for k := j + 1; k < len(edits); k++ {
				if edits[k].Function == edit.Function && edits[k].PC >= 0 {
					edits[k].PC = pcs[edits[k].PC]
				}
			}
			if edit.Function == "main" {
				if mainPC == nil {
					mainPC = pcs
				} else {
					for k, pc := range mainPC {
						mainPC[k] = pcs[pc]
					}
				}
			}
		}
	}
	return current, keep, mainPC
}

func (memo *searchMemo) measureAtDepth(p *ir.Program, trial bool) (Output, error) {
	var names hotSet
	var hot ir.Func
	var edits []ir.SpeedSite
	for _, f := range p.Funcs {
		if f.Hot == 0 {
			continue
		}
		hot = f
		names = append(names, f.Name)
		if f.Hot >= 2 {
			edits = append(edits, ir.SpeedSite{Function: f.Name, PC: -1, Kind: "local code"}, ir.SpeedSite{Function: f.Name, PC: -1, Kind: "memory"})
		}
	}
	if len(names) == 0 {
		if memo != nil && memo.profile != nil {
			return Output{}, fmt.Errorf("-profile requires a reachable hot function")
		}
		return memo.measureVariant(p, trial, nil, nil)
	}
	edits = append(edits, p.SpeedSites()...)
	p = p.WithLoopCounts()
	base, err := memo.measureVariant(p, trial, nil, nil)
	if err != nil {
		return Output{}, err
	}
	// Price the same bank choices in the reference image and each speed
	// candidate before computing the byte delta.
	base = memo.scheduleImage(base, trial)
	var profile *SpeedProfile
	if memo != nil {
		profile = memo.profile
	}
	weights, err := speedWeights(p, base, profile)
	if err != nil {
		return Output{}, err
	}
	report := &SpeedReport{Function: strings.Join(names, ", "), DefaultBytes: len(base.Image), Decision: "no profitable speed changes", Weights: weights}
	build := func(choices []ir.SpeedSite) (Output, bool) {
		candidate, keep, pcs := speedProgram(p, choices)
		if candidate == nil {
			return Output{}, false
		}
		out, err := memo.compileVariant(candidate, trial, nil, keep)
		if err != nil {
			return Output{}, false
		}
		out = memo.scheduleImage(out, trial)
		remapMain(out, pcs)
		return out, true
	}
	// Function annotations have no byte budget. Price a group of
	// arithmetic changes once, including the requested placement work.
	// If the group loses, keep the individual placement and constant
	// shift trials without retrying each wide operation.
	if len(names) == 1 {
		if group := arithmeticGroup(hot, edits); len(group) > 0 {
			if out, ok := build(group); ok {
				report.DefaultScore, report.Score = speedCost(base, weights), speedCost(out, weights)
				if report.Score < report.DefaultScore {
					report.Changes = group
					return finishSpeed(base, out, report, nil, nil), nil
				}
			}
			edits = slices.DeleteFunc(edits, wideArithmeticSite)
		}
	}
	return pickSpeed(base, report, edits, nil, build), nil
}

func wideArithmeticSite(e ir.SpeedSite) bool {
	return e.Kind == "multiply" || e.Kind == "variable shift"
}

func arithmeticGroup(f ir.Func, edits []ir.SpeedSite) []ir.SpeedSite {
	if len(edits) < 2 || len(edits) > 32 || !slices.ContainsFunc(edits, wideArithmeticSite) {
		return nil
	}

	var group []ir.SpeedSite
	for _, e := range edits {
		switch e.Kind {
		case "multiply", "variable shift", "local code", "memory":
		case "shift":
			// Avoid expanding a long rotate chain in the combined trial.
			if pc := e.PC; pc == 0 || f.Code[pc-1].Op != ir.OpConst || f.Code[pc-1].Dst != f.Code[pc].Y || f.Code[pc-1].Value > 7 {
				continue
			}
		default:
			return nil
		}
		group = append(group, e)
	}
	return group
}

type speedSearch struct {
	workers *searchMemo // Only independent screening links can run concurrently.
	edits   []ir.SpeedSite
	build   func([]ir.SpeedSite) (Output, bool)
}

func pickSpeed(base Output, report *SpeedReport, edits []ir.SpeedSite, budgets map[string]int, build func([]ir.SpeedSite) (Output, bool)) Output {
	search := speedSearch{edits: edits, build: build}
	out, _ := search.selectSpeed(base, report, budgets, nil)
	return out
}

func (search speedSearch) localCode(e ir.SpeedSite) ir.SpeedSite {
	for _, v := range search.edits {
		if v.Kind == "local code" && v.Function == e.Function && v.Region == e.Region {
			return v
		}
	}
	return ir.SpeedSite{}
}

// Rank independent changes by cycles saved per additional linked byte.
func (search speedSearch) rank(base Output, weights map[string]int, initial int64) ([]speedOption, Output) {
	var options []speedOption
	// The first ranked edit is tried against the unchanged base. Keep
	// just its image, using the same tie order as the stable sort.
	var first speedOption
	var linked Output

	// Unrolling may itself create enough repetition to trigger outlining.
	// Compare the linked version with and without shared helpers.
	var trials []speedOption
	for _, e := range search.edits {
		trials = append(trials, speedOption{site: e})
		if (e.Trips > 0 || e.Kind == "shift") && slices.Contains(search.edits, search.localCode(e)) {
			trials = append(trials, speedOption{site: e, local: true})
		}
	}
	// Consume bounded batches in source order to preserve ties.
	width := cap(search.workers.workerSlots()) + 1
	for batch := range slices.Chunk(trials, width) {
		images := make([]Output, len(batch))
		search.workers.parallel(len(batch), width, func(i int) {
			o := &batch[i]
			choices := []ir.SpeedSite{o.site}
			if o.local {
				choices = append(choices, search.localCode(o.site))
			}
			if out, ok := search.build(choices); ok {
				o.gain = initial - speedCost(out, weights)
				o.bytes = len(out.Image) - len(base.Image)
				images[i] = out
			}
		})
		for i, o := range batch {
			if o.gain > 0 {
				if len(options) == 0 || betterSpeed(o, first) {
					first, linked = o, images[i]
				}
				options = append(options, o)
			}
		}
	}
	slices.SortStableFunc(options, func(a, b speedOption) int {
		if betterSpeed(a, b) {
			return -1
		}
		if betterSpeed(b, a) {
			return 1
		}
		return 0
	})

	return options, linked
}

// A nil plan ranks independent edits. A supplied plan replays only the
// accepted combinations, checking each against the actual preceding image.
func (search speedSearch) selectSpeed(base Output, report *SpeedReport, budgets map[string]int, plan []speedOption) (Output, []speedOption) {
	edits, build := search.edits, search.build
	accepted := []speedOption{}
	weights := report.Weights
	initial := speedCost(base, weights)
	best, cost := base, initial
	spent := map[string]int{}
	options := plan
	var linked Output
	if plan == nil {
		options, linked = search.rank(base, weights, initial)
	}
	// Re-link each combination since sharing and placement change both
	// the cycle cost and the flash footprint.
	try := func(e ir.SpeedSite, local bool) {
		// Full and paired expansion are alternatives for the same back edge.
		if e.Trips > 0 && slices.ContainsFunc(report.Changes, func(c ir.SpeedSite) bool {
			return c.Trips > 0 && c.Function == e.Function && c.PC == e.PC && c.Kind != e.Kind
		}) {
			return
		}
		choices := slices.Clone(report.Changes)
		if !slices.Contains(choices, e) {
			choices = append(choices, e)
		}
		if local && !slices.Contains(choices, search.localCode(e)) {
			choices = append(choices, search.localCode(e))
		}
		if len(choices) == len(report.Changes) {
			return
		}
		out, ok := linked, true
		if linked.Image == nil || len(report.Changes) != 0 || e != options[0].site || local != options[0].local {
			out, ok = build(choices)
		}
		if ok {
			delta := len(out.Image) - len(best.Image)
			if cap, limited := budgets[e.Region]; limited && spent[e.Region]+delta > cap {
				return
			}
			if e.Region != "" {
				// A layout change elsewhere cannot justify spending this budget.
				own := map[string]int{e.Region: weights[e.Region]}
				if speedCost(out, own) >= speedCost(best, own) {
					return
				}
			}
			if n := speedCost(out, weights); n < cost {
				spent[e.Region] += delta
				best, cost = out, n
				report.Changes = choices
				accepted = append(accepted, speedOption{site: e, local: local})
			}
		}
	}
	// A later choice can make a rejected edit cheap by changing sharing
	// or placement. Retry the affected prefix once to bound link work.
	retry := 0
	for i, o := range options {
		before := len(report.Changes)
		try(o.site, o.local)
		if len(report.Changes) > before {
			retry = i
		}
	}
	for _, o := range options[:retry] {
		try(o.site, o.local)
	}
	if plan == nil {
		for _, e := range edits {
			if e.Kind == "local code" && slices.ContainsFunc(report.Changes, func(c ir.SpeedSite) bool { return c.Function == e.Function && c.Region == e.Region }) {
				try(e, false)
			}
		}
	}
	report.DefaultScore, report.Score = initial, cost
	return finishSpeed(base, best, report, budgets, spent), accepted
}

func finishSpeed(base, best Output, report *SpeedReport, budgets, spent map[string]int) Output {
	if len(report.Changes) > 0 {
		report.Decision = "optimized for speed"
	}
	report.Bytes = len(best.Image)
	report.ByteDelta = report.Bytes - report.DefaultBytes
	report.Sites = shiftCosts(base, best)
	if len(budgets) > 0 {
		report.Budgets = budgets
		report.Spent = spent
	}
	if budgets != nil {
		report.Functions = best.Map.Speed
	}
	best.Map.Speed = report
	best.loops = nil
	best.shiftCounts = nil
	return best
}

func shiftCosts(base, fast Output) []ShiftCost {
	var sites []ShiftCost
	for label, addr := range fast.Map.Code {
		const marker = ".hotshift."
		j := strings.LastIndex(label, marker)
		if j < 0 {
			continue
		}
		name, suffix := label[:j], label[j+len(marker):]
		i := strings.LastIndexByte(name, '.')
		if i < 0 {
			continue
		}
		_, shared := base.Map.Code[name+".right.shared"]
		if _, ok := base.Map.Code[name+".right"]; !ok && !shared {
			continue
		}
		n, err := strconv.Atoi(suffix)
		if err != nil || n < 1 || n > 7 || base.shiftCounts[name+".right"] != n {
			continue
		}
		// Use the linked CALL form when the rotate loop is shared.
		dev := base.Map.Device()
		cycles := func(op byte) int { base, _ := dev.Timing(op); return base }
		_, taken := dev.Timing(0xd8)
		// MOV R6/direct, MOV R7/direct, MOV R0/#n, loop, MOV direct/R6.
		slow := cycles(0xae) + cycles(0xaf) + cycles(0x78) + n*(6+cycles(0xd8)) + (n-1)*taken + cycles(0x8e)
		if shared {
			call := base.Image[uint32(base.Map.Code[name+".right.shared"])]
			slow += cycles(call) + cycles(0x22)
		}
		// Two loads, four one-clock rotates/exchanges per bit except
		// the final exchange, then MOV direct,A.
		quick := cycles(0xae) + cycles(0xe5) + 4*min(n, 8-n) - 1 + cycles(0xf5)
		sites = append(sites, ShiftCost{name[:i], addr, n, slow, quick, quick - slow})
	}
	slices.SortFunc(sites, func(a, b ShiftCost) int { return a.Address - b.Address })
	return sites
}

// The low byte of x >> n also equals the high byte of x << (8-n).
// Choose the shorter direction. XCH keeps the two lanes in A and R6
// without disturbing carry. Load both bytes low first even for volatile x.
func unrolledShift(pc int, src, dst string, n int) emitter {
	return func(a *Asm, data map[string]int, label func(int) string) {
		a.Label(label(pc) + ".hotshift." + strconv.Itoa(n))
		base := data[src]
		op, count := opRRC, n
		if n <= 4 {
			a.emit(opMOVRD, 6, base)
			a.emit(opMOVAD, base+1)
		} else {
			op, count = opRLC, 8-n
			a.emit(opMOVAD, base)
			a.emit(opMOVRD, 6, base+1)
		}
		for k := range count {
			if k != 0 {
				a.emit(opXCHR6)
			}
			a.emit(op)
			a.emit(opXCHR6)
			a.emit(op)
		}
		a.emit(opMOVDA, data[dst])
	}
}
