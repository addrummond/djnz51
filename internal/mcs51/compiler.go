package mcs51

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
	"github.com/addrummond/djnz51/internal/target"
)

type Map struct {
	InlineSeed    uint64
	ImageSHA256   string                  `json:",omitempty"`
	Metadata      []ir.MetadataFact       `json:",omitempty"`
	StateValues   map[string][]int        `json:",omitempty"` // Stored byte indexes the original integer values.
	Semihosting   *target.Semihosting     `json:",omitempty"`
	Scheduler     *Scheduler              `json:",omitempty"`
	FixedCode     map[string]ir.CodeRange `json:",omitempty"`
	Target        target.Profile
	RAMRegions    map[string]string            `json:",omitempty"` // Source constraints on allocated objects.
	Recursion     map[string]ir.RecursionLimit `json:",omitempty"`
	PointerBytes  map[string]int               `json:",omitempty"` // Physical widths for compact pointer slots. Zero denotes a fixed base.
	FunctionBytes map[string]int
	StorageBytes  map[string]int `json:",omitempty"` // Placed objects and named slots. BIT and SBIT use one bit per entry.
	StackBase     int            `json:",omitempty"`
	CallFloor     map[string]int `json:",omitempty"`
	Speed         *SpeedReport   `json:",omitempty"`
	Interrupts    []Interrupt    `json:",omitempty"`
	BankBytes     map[string]int `json:",omitempty"` // Persistent DATA in dedicated interrupt banks.
	Placement     place.Result
	Overlays      map[string]string `json:",omitempty"` // Logical object to physical reservation.
	Locations     map[string]place.Location
	Code, Data    map[string]int
	Frames        map[string]int
	FrameBase     map[string]int
	SourceFiles   map[string]string
	HelperStack   int `json:",omitempty"`
	RAM, Stack    int
	StackPath     []string
	MainReturns   bool
}
type Output struct {
	Warnings     []string `json:",omitempty"`
	traces       []ir.LoopTrace
	marks        []*ir.Optimization
	slotFolds    []ir.SlotFold
	removedTests []ir.RemovedTest
	unreachable  []int
	regions      []regionSpan
	imageEnd     int // One past the last occupied address in a linked trial.
	probe        *probe
	finalist     *finalist
	schedule     *schedulePlan
	contributors map[int][]int
	shiftCounts  map[string]int
	loops        []loopSpan            // Candidate-only instruction weights, discarded after selection.
	Conventions  map[string]Convention `json:",omitempty"`
	Image        ihex.Image
	Listing      string
	Map          Map
}

func width(t ir.Type) int {
	return t.Width()
}

func Compile(src []byte, trial bool) (Output, error) {
	out, err := (buildCache{}).measure([]ir.Unit{{Source: src}}, Options{Trial: trial})
	if err == nil {
		err = out.CheckFlash()
	}
	if err != nil {
		return Output{}, err
	}
	return out, nil
}
func compileProgram(p *ir.Program, trial bool) (Output, error) {
	out, err := new(searchMemo).measureHot(p, trial)
	if err == nil {
		err = out.CheckFlash()
	}
	if err != nil {
		return Output{}, err
	}
	return out, nil
}
func compilePlaced(p *ir.Program, trial bool, fixed map[string]string) (Output, error) {
	p, err := p.Evaluate()
	if err != nil {
		return Output{}, err
	}
	memo := new(searchMemo)
	out, err := sizeRecursion(p, func(q *ir.Program) (Output, error) { return memo.compileVariant(q, trial, fixed, nil) })
	out.Map.Metadata = p.Metadata
	out.Warnings = p.Warnings
	return out, err
}
func (memo *searchMemo) compileVariant(p *ir.Program, trial bool, fixed map[string]string, hot hotSet) (Output, error) {
	out, err := memo.measureVariant(p, trial, fixed, hot)
	if err != nil {
		return Output{}, err
	}
	if err = out.CheckFlash(); err != nil {
		return Output{}, err
	}
	return out, nil
}

// HaltPCs returns linked completion sites, excluding unmarked idle loops.
func HaltPCs(code map[string]int) []uint16 {
	var pcs []uint16
	for name, pc := range code {
		if (name == "@halt" || strings.HasPrefix(name, "@halt.")) && pc >= 0 && pc <= 0xffff {
			pcs = append(pcs, uint16(pc))
		}
	}
	slices.Sort(pcs)
	return slices.Compact(pcs)
}

// Internal layout experiments use the classic comparison geometry.
func (m Map) Device() target.Profile {
	if m.Target.Name != "" {
		return m.Target
	}
	dev, _ := target.Parse("classic")
	return dev
}

// CheckFlash checks the highest linked address, including vector gaps.
func (out Output) CheckFlash() error {
	if err := out.checkFixedCode(); err != nil {
		return err
	}
	return out.Image.Validate([]ihex.Range{{Start: 0, End: uint32(out.Map.Device().FlashBytes - 1)}})
}

func (out Output) checkFixedCode() error {
	for _, name := range slices.Sorted(maps.Keys(out.Map.FixedCode)) {
		r := out.Map.FixedCode[name]
		if r.Address+r.Size > out.Map.Device().FlashBytes {
			return fmt.Errorf("code_at object %s outside target flash", name)
		}
		for pc := r.Address; pc < r.Address+r.Size; pc++ {
			if _, ok := out.Image[uint32(pc)]; ok {
				return fmt.Errorf("code_at object %s overlaps linked image at 0x%04X", name, pc)
			}
		}
	}
	return nil
}

// The folded and inlined alternatives are independent until selection.
// Resolve ties in input order regardless of which worker finishes first.
func (memo *searchMemo) chooseProgram(p, q *ir.Program, build func(*ir.Program) (Output, error)) (Output, error, bool) {
	if q == p {
		out, err := build(p)
		return out, err, false
	}
	var base, opt Output
	var err, fail error
	memo.pair(func() { base, err = build(p) }, func() { opt, fail = build(q) })
	if fail == nil && (err != nil || compareImages(opt, base) < 0) {
		return opt, nil, true
	}
	return base, err, false
}

// Compare the countdowns as a group against the original linked image.
// Changes in placement or code sharing can outweigh cheaper loop control.
func (memo *searchMemo) measureVariant(p *ir.Program, trial bool, fixed map[string]string, hot hotSet) (Output, error) {
	return memo.measureLoops(p, trial, fixed, hot, 0)
}

// A zero mask tries every applicable form. Replaying a shortlist
// requires all the requested loop rewrites to remain applicable.
func (memo *searchMemo) measureLoops(p *ir.Program, trial bool, fixed map[string]string, hot hotSet, forms loopRewrite) (Output, error) {
	// Survey trials share immutable IR. Full searches own mutable inlining
	// summaries and must still finish one variant before starting the next.
	type choice struct {
		p       *ir.Program
		pcs     []int
		rewrite loopRewrite
		out     Output
		err     error
	}
	var choices []choice
	for _, rewrite := range []loopRewrite{originalLoop, countdownLoop, inductionLoop} {
		if forms != 0 && forms&rewrite == 0 {
			continue
		}
		q, pcs := rewrite.apply(p)
		if rewrite != originalLoop && q == p {
			if forms != 0 {
				return Output{}, errNoGain
			}
			continue
		}
		choices = append(choices, choice{p: q, pcs: pcs, rewrite: rewrite})
	}
	if len(choices) == 0 {
		return Output{}, errNoGain
	}
	if len(choices) == 1 && forms == 0 && (memo == nil || memo.regions == nil) {
		return memo.measurePointerSlots(p, trial, fixed, hot)
	}
	limit := 1
	if memo != nil && memo.survey {
		limit = len(choices)
	}
	memo.parallel(len(choices), limit, func(i int) {
		c := &choices[i]
		c.out, c.err = memo.measurePointerSlots(c.p, trial, fixed, hot)
	})
	best := &choices[0]
	for i := 1; i < len(choices); i++ {
		c := &choices[i]
		if c.err == nil && (best.err != nil || compareImages(c.out, best.out) < 0) {
			best = c
		}
	}
	if f := best.out.finalist; f != nil && best.err == nil && memo != nil && memo.regions != nil {
		f.loop = best.rewrite
		for _, c := range choices {
			if c.err == nil && c.out.size() <= best.out.size()+surveyWindow && fitsFlash(c.out) == fitsFlash(best.out) {
				f.closeLoops |= c.rewrite
			}
		}
	}
	if best.err == nil {
		remapMain(best.out, best.pcs)
	}
	return best.out, best.err
}

// Compare complete images because narrower slots can change placement,
// inlining and branch distances. Prefer the smaller slots on a flash tie.
func (memo *searchMemo) measurePointerSlots(p *ir.Program, trial bool, fixed map[string]string, hot hotSet) (Output, error) {
	base, err := memo.measureStorage(p, trial, fixed, hot)
	if err != nil {
		return base, err
	}
	slots := compactSlots(p, base.Map, fixed)
	if len(slots) == 0 {
		return base, nil
	}
	narrow, pcs := compactStorage(p, slots)
	if err := narrow.Verify(); err != nil {
		return base, nil
	}
	opt, fail := memo.measureStorage(narrow, trial, fixed, hot)
	if fail != nil || compareImages(opt, base) > 0 {
		return base, nil
	}
	for _, c := range slots {
		if !c.valid(opt.Map) {
			return base, nil
		}
	}
	if opt.finalist != nil {
		opt.finalist.pointers = slots
	}
	opt.Map.PointerBytes = map[string]int{}
	for name, c := range slots {
		n := c.storage.Width()
		if c.fixed {
			n = 0
		}
		opt.Map.PointerBytes[name] = n
	}
	remapMain(opt, pcs)
	return opt, nil
}

func (memo *searchMemo) measureStorage(p *ir.Program, trial bool, fixed map[string]string, hot hotSet) (Output, error) {
	p, forwarded := p.ForwardCallResults()
	q, pcs := p.FoldConstants()
	constants, foldedPCs := q, pcs
	q = q.BindArguments()
	finish := func(q *ir.Program, pcs []int, base Output, err error) (Output, error) {
		if memo != nil && memo.survey {
			base.finalist = &finalist{p: q}
		} else {
			base = memo.optimizeStorage(q, base, trial, hot, fixed)
		}
		if base.Image != nil || base.probe != nil {
			err = nil
		}
		if err == nil {
			remapMain(base, pcs)
			remapMain(base, forwarded)
		}
		return base, err
	}
	// Survey links read immutable inputs. Full searches update their
	// inlining summaries and must run in the original sequence.
	type variant struct {
		p   *ir.Program
		pcs []int
		out Output
		err error
	}
	variants := []variant{{p: q, pcs: pcs}}
	if copies, copyPCs := constants.ExpandMemcpy(); copies != constants {
		if foldedPCs != nil {
			mapping := slices.Clone(foldedPCs)
			if copyPCs != nil {
				for k, pc := range mapping {
					mapping[k] = copyPCs[pc]
				}
			}
			copyPCs = mapping
		}
		variants = append(variants, variant{p: copies.BindArguments(), pcs: copyPCs})
	}
	if simplified, mapping := p.SimplifyArithmetic(); simplified != p {
		variants = append(variants, variant{p: simplified.BindArguments(), pcs: mapping})
	}
	limit := 1
	if memo != nil && memo.survey {
		limit = len(variants)
	}
	build := func(candidate *ir.Program) (Output, error) { return memo.inlineVariant(candidate, trial, fixed, hot) }
	memo.parallel(len(variants), limit, func(i int) {
		v := &variants[i]
		if i == 0 {
			var folded bool
			v.out, v.err, folded = memo.chooseProgram(p, v.p, build)
			if !folded {
				v.p, v.pcs = p, nil
			}
		} else {
			v.out, v.err = build(v.p)
		}
		v.out, v.err = finish(v.p, v.pcs, v.out, v.err)
	})
	base, err := variants[0].out, variants[0].err
	for _, v := range variants[1:] {
		if v.err == nil && (err != nil || compareImages(v.out, base) < 0) {
			base, err = v.out, nil
		}
	}
	return base, err
}

func (memo *searchMemo) inlineVariant(p *ir.Program, trial bool, fixed map[string]string, hot hotSet) (Output, error) {
	q, pcs := inlineExcept(p, hot...)
	out, err, inlined := memo.chooseProgram(p, q, func(candidate *ir.Program) (Output, error) {
		return memo.emitProgram(candidate, trial, fixed, hot)
	})
	if inlined {
		remapMain(out, pcs)
	}
	return out, err
}

// Retain the original main instruction labels used by debugger clients.
func remapMain(opt Output, pcs []int) {
	if len(pcs) == 0 {
		return
	}
	if opt.finalist != nil {
		// Remap the final linked image after all exclusion choices.
		opt.finalist.mappings = append(opt.finalist.mappings, pcs)
		return
	}
	if opt.probe != nil {
		opt.probe.pcs = pcs
		return
	}
	if opt.schedule != nil {
		opt.schedule.mappings = append(opt.schedule.mappings, pcs)
	}
	codes := maps.Clone(opt.Map.Code)
	for old, pc := range pcs {
		opt.Map.Code[fmt.Sprintf("main.%d", old)] = codes[fmt.Sprintf("main.%d", pc)]
	}
}
func (memo *searchMemo) emitProgram(p *ir.Program, trial bool, fixed map[string]string, hot hotSet) (Output, error) {
	var opt Output
	var fail error
	limit := 0
	// Once a spill makes upper stacks competitive, price that alternative
	// first. The lower stack still decides eligibility and wins all ties.
	first := memo != nil && memo.survey && len(fixed) == 0 && memo.upperFirst.Load()
	if first {
		opt, fail = memo.emitStack(p, trial, fixed, hot, true)
		if fail == nil {
			limit = stackLimit(opt)
		}
	}
	base, err := memo.tryStack(p, trial, fixed, hot, false, limit)
	if limit > 0 && err == errNoGain {
		return opt, nil
	}
	if err != nil || len(fixed) != 0 || !canRaiseStack(base.Map) {
		return base, err
	}
	if !first {
		opt, fail = memo.emitStack(p, trial, fixed, hot, true)
	}
	if fail == nil && compareImages(opt, base) < 0 {
		if memo != nil && memo.survey {
			memo.upperFirst.Store(true)
		}
		return opt, nil
	}
	return base, nil
}

// Ties belong to the lower stack. When the upper stack overflows or
// outlining uses a different flash capacity, preserve every image that
// could fit either comparison, even if it occupies more bytes.
func stackLimit(upper Output) int {
	flash, classic := upper.Map.Device().FlashBytes, (Map{}).Device().FlashBytes
	if flash != classic || !fitsFlash(upper) {
		return max(upper.size(), flash, classic) + 1
	}
	return upper.size() + 1
}

func canRaiseStack(m Map) bool {
	return m.StackBase == 0 && m.Stack != 0 && (m.Placement.IndirectEnd > 128 || m.Placement.ExternalEnd > 0)
}

func (memo *searchMemo) emitStack(p *ir.Program, trial bool, fixed map[string]string, hot hotSet, upper bool) (Output, error) {
	return memo.tryStack(p, trial, fixed, hot, upper, 0)
}

func (memo *searchMemo) tryStack(p *ir.Program, trial bool, fixed map[string]string, hot hotSet, upper bool, limit int) (Output, error) {
	q, borrowed := borrowInputs(p)
	if memo != nil && memo.survey {
		var pruned, ineligible atomic.Bool
		out, err, _ := memo.chooseProgram(p, q, func(v *ir.Program) (Output, error) {
			var args borrowedParams
			if v != p {
				args = borrowed
			}
			out, err := memo.emitCandidate(v, trial, fixed, hot, upper, args, 0, false, limit)
			if limit > 0 && (err == nil || err == errNoGain) {
				if err == errNoGain {
					pruned.Store(true)
				}
				if !canRaiseStack(out.Map) {
					ineligible.Store(true)
				}
			}
			return out, err
		})
		// Borrowing can change whether the winning lower placement spills.
		if pruned.Load() {
			if ineligible.Load() {
				return memo.emitStack(p, trial, fixed, hot, upper)
			}
			if err != nil {
				return Output{}, errNoGain
			}
		}
		return out, err
	}
	base, err := memo.emitArguments(p, trial, fixed, hot, upper, nil)
	if borrowed != nil {
		opt, fail := memo.emitArguments(q, trial, fixed, hot, upper, borrowed)
		if fail == nil && (err != nil || compareImages(opt, base) < 0) {
			return opt, nil
		}
	}
	return base, err
}

func (memo *searchMemo) emitArguments(p *ir.Program, trial bool, fixed map[string]string, hot hotSet, upper bool, borrowed borrowedParams) (Output, error) {
	return memo.emitCandidate(p, trial, fixed, hot, upper, borrowed, 0, false, 0)
}

func emitSearch(p *ir.Program, trial bool, fixed map[string]string, hot hotSet, upper bool, borrowed borrowedParams, extra int) (Output, error) {
	return (*searchMemo)(nil).emitCandidate(p, trial, fixed, hot, upper, borrowed, extra, extra > 0, 0)
}

// Register allocation is independent of stack space for nested helpers.
func (memo *searchMemo) emitCandidate(p *ir.Program, trial bool, fixed map[string]string, hot hotSet, upper bool, borrowed borrowedParams, extra int, registers bool, limit int) (Output, error) {
	return memo.emitBanked(p, trial, fixed, hot, upper, borrowed, extra, registers, limit, bankPlan{})
}

func (memo *searchMemo) emitBanked(p *ir.Program, trial bool, fixed map[string]string, hot hotSet, upper bool, borrowed borrowedParams, extra int, registers bool, limit int, banks bankPlan) (Output, error) {
	return memo.emitTrial(p, trial, fixed, hot, upper, borrowed, extra, registers, limit, banks, false)
}

func (memo *searchMemo) emitTrial(p *ir.Program, trial bool, fixed map[string]string, hot hotSet, upper bool, borrowed borrowedParams, extra int, registers bool, limit int, banks bankPlan, priceInline bool) (result Output, failure error) {
	var stats *BuildStats
	var stop func()
	if memo != nil && memo.stats != nil {
		stats = memo.stats
		stats.candidates.Add(1)
		defer func() {
			switch failure {
			case nil:
				if result.probe != nil && !result.probe.measured {
					stats.probes.Add(1)
				} else {
					stats.emitted.Add(1)
				}
			case errNoGain:
				stats.pruned.Add(1)
			default:
				stats.failed.Add(1)
			}
		}()
	}
	original := p
	planner := &overlayPlanner{original: p}
	p = sharedAggregates(p)
	var facts []*functionFacts
	if memo != nil {
		facts = make([]*functionFacts, len(p.Funcs))
	}
	m, slots, plans, err := memo.placeCandidate(p, fixed, upper, extra, banks, planner, facts)
	// Some programs fill upper IDATA with arrays. Try reserving the
	// helper stack in direct RAM before considering spills.
	if err != nil && extra > 0 && upper {
		upper = false
		m, slots, plans, err = memo.placeCandidate(p, fixed, upper, extra, banks, planner, facts)
	}
	for err == errDirectOverflow {
		q := spillLocals(p)
		if q == nil {
			q = spillGroup(p, true)
		}
		if q == nil {
			break
		}
		p = q
		m, slots, plans, err = memo.placeCandidate(p, fixed, upper, extra, banks, planner, facts)
	}
	if err != nil {
		return Output{}, err
	}
	if stats != nil {
		stats.placed.Add(1)
		stop = stats.lowering.measure()
	}
	spaces := pointerSpaces(p, m)
	// Each IR operation emits a source marker and typically one or
	// more machine instructions before the register passes.
	count := irInstructionCount(p)
	buffers := memo.assemblyPool()
	a := Asm{sb1: m.Target.EFM8SB1(), skipPeephole: memo != nil && memo.skipPeephole, far: p.FarPointers, extended: m.Device().XDATABytes > 256,
		owner: buffers, nodes: buffers.initialNodes(count), multi: memo != nil && memo.listing}
	defer a.releaseNodes()
	for _, f := range p.Funcs {
		if f.Hot > 0 || slices.ContainsFunc(f.Code, func(i ir.Inst) bool { return i.Region != nil }) {
			a.shiftCounts = map[string]int{}
			break
		}
	}
	tables, pc := p.Tables, 3
	if len(p.Addresses) != 0 {
		a.tableStarts = make(map[string]int)
	}
	if len(p.FixedCode) != 0 {
		m.FixedCode = p.FixedCode
		tables = slices.DeleteFunc(slices.Clone(tables), func(t ir.Table) bool { _, fixed := p.FixedCode[t.Name]; return fixed })
		// Absolute symbols consume no bytes. Start the reset vector at
		// zero independently of the final reserved range.
		for _, name := range slices.Sorted(maps.Keys(p.FixedCode)) {
			a.Org(p.FixedCode[name].Address)
			a.Label(name)
		}
		a.Org(0)
	}
	// Reset can fall through unless vectors or trial placement separate it from startup.
	if trial || len(m.Interrupts) != 0 {
		a.jump(opLJMP, "@start")
	}
	for _, irq := range m.Interrupts {
		if !trial {
			tables = a.fillVectorGap(tables, irq.Address-pc)
			pc = irq.Address + 3
		}
		a.Org(irq.Address)
		if irq.FirmwareManaged {
			a.jump(opLJMP, irq.Handler)
		} else {
			a.jump(opLJMP, "@irq."+irq.Handler)
		}
	}
	if trial {
		a.Org(0x800)
	}
	a.Label("@start")
	a.emit(opMOVDI, 0x81, max(m.RAM, m.StackBase)-1)
	initialize(&a, m.Placement, m.Device())
	initializeValues(&a, m.Placement, p.Initial, false)
	initializeAddresses(&a, m, p.Addresses)
	if s := m.Scheduler; s != nil {
		a.emit(opMOVDI, m.Data["__state"], 2)
		a.emit(opMOVDI, s.Remaining, s.Quantum)
		a.emit(opMOVDI, s.Busy, 0)
	}
	if !p.FirmwareIRQs {
		enableInterrupts(&a, m.Interrupts, m.Device())
	}
	trap := ""
	if _, ok := m.Locations["__c2_output"]; ok {
		for _, f := range p.Funcs {
			if semihostFunction(f, "__c2_trap") {
				trap = f.Name
				break
			}
		}
	}
	if m.MainReturns {
		a.jump(opLCALL, "main")
		if m.Scheduler != nil {
			a.emit(opCLRBIT, 0xaf)
		}
		if trap != "" {
			// Use only the two stack bytes just released by main. A
			// producer might live exclusively in another thread or ISR.
			a.emit(opMOVRI, 0, m.Locations["__c2_output"].Address)
			a.emit(opMOVAAtR0)
			a.jump(opJZ, "@halt")
			a.jump(opLCALL, trap)
			a.emit(opMOVAtR0I, 0)
		}
		a.Label("@halt")
		a.jump(opSJMP, "@halt")
	}
	// Emitters bind DATA operands and the current function's synthetic
	// @arg slots here. Each candidate owns its bindings.
	var wordArithmetic bool
	shortenRegisters(a.nodes)
	bindings := maps.Clone(m.Data)
	emit := func(j int, f ir.Func) bool {
		var x *functionFacts
		if facts != nil {
			x = facts[j]
		}
		start := len(a.nodes)
		deferred := lowerFunction(&a, f, m, bindings, slots, plans[f.Name], spaces[f.Name], borrowed, x)
		// Whole-function local code gets the same exit optimizations as
		// a marked statement. Keep trial flags out of cached fragments.
		if hot.has(f.Name) {
			for i := start; i < len(a.nodes); i++ {
				if a.nodes[i].op == opRET || a.nodes[i].op == opLCALL {
					a.nodes[i].localCode = true
				}
			}
		}
		return deferred
	}
	// Fall through directly to a main with no reachable return.
	for j, f := range p.Funcs {
		if f.Name == "main" {
			wordArithmetic = emit(j, f) || wordArithmetic
		}
	}
	for j, f := range p.Funcs {
		// Interrupt and thread specialization can clone the stateless
		// NOP/RET leaf. Alias the copies to one breakpoint without
		// sharing any of the producers' frames.
		if trap != "" && f.Name != trap && semihostFunction(f, "__c2_trap") {
			a.Line(0)
			a.Label(f.Name)
			a.jump(opLJMP, trap)
			a.Label("@end." + f.Name)
		} else if f.Name != "main" {
			wordArithmetic = emit(j, f) || wordArithmetic
		}
	}
	afterFunctions := len(a.nodes)
	a.Line(0)
	if p.FirmwareIRQs && len(m.Interrupts) > 0 {
		a.Label("@irq.return")
		if m.Scheduler != nil && paged(m) {
			a.emit(opPOP, 0xa7)
			a.Label("@irq.restored")
		}
		interruptReturn(&a)
	} else {
		for _, irq := range m.Interrupts {
			emitInterrupt(&a, irq)
		}
	}
	for _, t := range tables {
		a.table(t)
	}
	a.fixTablePointers(p.Addresses, m)
	a.tableStarts = nil
	shortenRegisters(a.nodes[afterFunctions:])
	buffers.observeNodes(len(a.nodes))
	if stats != nil {
		stop()
	}
	survey := memo != nil && memo.survey && !registers && extra == 0 && len(hot) == 0
	priceInline = priceInline && registers && extra > 0 && len(hot) == 0 && banks.count() == 1 && memo != nil && !memo.schedule && !memo.survey
	canMeasure := trap == "" && m.Scheduler == nil && m.measurableData(p.Addresses, trial)
	measureOnly := (survey || priceInline) && canMeasure
	if measureOnly {
		// Only a fresh link of the winner needs merged source locations.
		a.multi = false
	}
	cacheProbe := survey && memo.scores.previous != nil
	rebuild := func() (Output, error) {
		if priceInline {
			return memo.emitCandidate(original, trial, fixed, hot, upper, borrowed, extra, true, 0)
		}
		return memo.emitArguments(original, trial, fixed, hot, upper, borrowed)
	}
	var promote map[string]frame
	if registers {
		promote = slots
	}
	var context registerContext
	boundInline := priceInline && limit > 0 && memo.scores.previous != nil && !memo.rankRegisters
	if measureOnly && (cacheProbe || boundInline) && banks.count() == 1 && memo.collectBanks == nil && memo.bankUse == nil && !memo.schedule && !memo.skipOutline {
		if stats != nil {
			stop = stats.registerKeys.measure()
		}
		key, pinned, ok := a.registerKey(p, m, slots, facts, registers, borrowed, &context)
		if stats != nil {
			stop()
		}
		if ok && boundInline {
			// Promotion and the accumulator ABI can change the winner.
			// Only reuse a proof that neither convention beats this bound.
			var hits *cacheReuse
			if stats != nil {
				hits = &stats.registerReuse
			}
			if floor := memo.scores.lookupTracked(key, hits); floor >= limit {
				memo.scores.record(key, floor)
				return Output{}, errNoGain
			}
			defer func() {
				if a.forwardedAdds.union(pinned) != pinned {
					return
				}
				if failure == errNoGain {
					memo.scores.record(key, limit)
				} else if failure == nil {
					memo.scores.record(key, min(result.size(), limit))
				}
			}()
		} else if ok {
			if hit, e := memo.reuseProbe(key, limit, true, rebuild); hit != nil || e != nil {
				return Output{Map: m, probe: hit}, e
			}
			defer func() { memo.recordProbe(key, limit, result, failure) }()
		}
	}
	if stats != nil {
		stop = stats.registers.measure()
	}
	a.refs = bindRegisterLabels(a.nodes)
	simplifyBranches(&a)
	forwardRegisters(&a)
	forward := reduceWithFacts(&a, p, m, promote, facts, registers && memo != nil && memo.rankRegisters, &context)
	a.cleanRegisters(memo, forward)
	reuseIDATA(&a, context.results)
	// Keep XOR masks available for case chaining and constant folding.
	for j := range a.nodes {
		n := &a.nodes[j]
		if n.op == opXRLI && n.args[0] == 255 {
			a.nodes[j].op = opCPL_A
			a.nodes[j].args = nil
		}
	}
	eligible := map[string]bool{}
	for name, fr := range slots {
		if (extra > 0 || fr.helperRoom) && !hot.has(name) {
			eligible[name] = true
		}
	}
	// A different convention can change shared tails and page placement.
	// Keep the original if it wins after linking or the alternative fails.
	var alt *Asm
	var changes map[string]accumulatorABI
	if a.multi {
		changes = map[string]accumulatorABI{}
	}
	if registers && m.Scheduler == nil {
		alt = a.planAccumulatorCalls(p, slots, borrowed, changes)
		if alt != nil {
			defer alt.releaseNodes()
		}
	}
	// Scheduling and bank relocation preserve branch identities. Both
	// conventions can use the same ID range with private scratch arrays.
	labelCount := len(a.refs.positions)
	a.refs.release()
	a.refs = nil
	if stats != nil {
		stop()
	}
	if memo != nil && memo.collectBanks != nil && m.Scheduler == nil {
		*memo.collectBanks = findBankUses(p, m, banks, &a, alt)
	}
	changed := true
	if memo != nil && memo.schedule {
		if stats != nil {
			stop = stats.scheduling.measure()
		}
		safe := context.safe
		if context.inputs == nil {
			safe = registerInputs(p, m, facts, nil, nil)
		}
		changed = scheduleSharing(&a, eligible, safe)
		if alt != nil && scheduleSharing(alt, eligible, safe) {
			changed = true
		}
		if stats != nil {
			stop()
		}
	}
	link := func(memo *searchMemo, a, alt *Asm, m Map, measureOnly bool) (result Output, failure error) {
		linkLimit := limit
		shareArithmetic(a, eligible, labelCount)

		var err error
		var cost *pageCost
		var selected map[string]accumulatorABI
		var img ihex.Image
		var labels map[string]int
		var lst string
		if m.Scheduler != nil {
			emitScheduler(a, m, p)
		} else if trimInterruptSaves(a, m.Interrupts) {
			if measureOnly {
				cost = new(pageCost)
			}
			if cacheProbe {
				if key, ok := memo.assemblyKey(a, eligible, &m); ok {
					bound := 0
					if cost != nil {
						bound = linkLimit
					}
					if hit, e := memo.reuseProbe(key, bound, false, rebuild); hit != nil || e != nil {
						return Output{Map: m, probe: hit}, e
					}
					defer func() { memo.recordProbe(key, bound, result, failure) }()
				}
			}
		} else {
			err = fmt.Errorf("invalid interrupt save sequence")
		}
		if memo != nil && memo.survey && !registers && extra == 0 && cost == nil {
			linkLimit = 0
		}
		normal := func() {
			if err == nil {
				if m.Scheduler != nil {
					img, labels, lst, err = a.buildThreaded(eligible, hot, m, memo, linkLimit)
					return
				}
				img, labels, lst, err = a.buildOutlined(eligible, hot, m, memo, linkLimit, cost)
			}
		}
		if alt == nil {
			normal()
		} else {
			alt.multi = a.multi
			var small ihex.Image
			var syms map[string]int
			var listing string
			var fail error
			var other *pageCost
			if measureOnly {
				other = new(pageCost)
			}
			memo.pair(normal, func() {
				shareArithmetic(alt, eligible, labelCount)
				if trimInterruptSaves(alt, m.Interrupts) {
					small, syms, listing, fail = alt.buildOutlined(eligible, hot, m, memo, linkLimit, other)
				} else {
					fail = fmt.Errorf("invalid interrupt save sequence")
				}
			})
			if other != nil && fail == nil && (err != nil || compareImages(other.onTarget(m), cost.onTarget(m)) < 0) {
				cost, err = other, nil
			}
			if small != nil && fail == nil && (err != nil || compareImages(Output{Map: m, Image: small}, Output{Map: m, Image: img}) < 0) {
				img, labels, lst, err = small, syms, listing, nil
				selected = changes
			}
		}
		if err == errNoGain && cost != nil && linkLimit > 0 {
			return Output{Map: m}, errNoGain
		}
		if err != nil {
			return Output{}, err
		}
		if cost != nil {
			hit := &probe{size: cost.size, overflow: cost.end > m.flashCeiling(), measured: true, rebuild: rebuild}
			return Output{Map: m, probe: hit}, nil
		}
		out, err := a.finishImage(p, m, trap, img, labels, lst)
		if err != nil {
			return Output{}, err
		}
		if len(fixed) == 0 && len(hot) == 0 && (memo == nil || !memo.schedule) && (registers || hasBankAggregate(m)) {
			// Re-run placement from the original owners on each scheduling trial.
			out.schedule = &schedulePlan{wordArithmetic: wordArithmetic, program: original, upper: upper, borrowed: borrowed, banks: maps.Clone(banks)}
		}
		if a.multi {
			out.Conventions = describeCalls(p, slots, borrowed, selected)
		}
		return out, nil
	}
	// A bank window changes only post-scheduling rewrites. Its paired
	// candidate has the same placement, call graph, ABI and register
	// allocation. Keep separate streams and interrupt metadata for linking.
	finish := func(memo *searchMemo, a, alt *Asm, m Map) (Output, error) {
		if memo != nil && memo.bankUse != nil {
			if m.Scheduler != nil || !applyBankUse(p, m, banks, memo.bankUse, a, alt) {
				return Output{}, errNoGain
			}
		}
		if banks.count() > 1 {
			owners := functionBanks(p, m.Interrupts)
			if writesBankSelect(p, owners) {
				return Output{}, fmt.Errorf("banked handler writes PSW bank selection")
			}
			relocateBank(a, owners)
			if alt != nil {
				relocateBank(alt, owners)
			}
		}
		if memo == nil || !memo.refineScheduled {
			return link(memo, a, alt, m, measureOnly)
		}
		// The first scheduled link sets the size gate for page refinement.
		// When operands are independent of final addresses, validate the
		// layouts without building an image or listing for this comparison.
		copyLink := func(price bool) (Output, error) {
			normal, other, initial := copySchedule(a, alt, m)
			defer normal.releaseNodes()
			if other != nil {
				defer other.releaseNodes()
			}
			return link(memo, normal, other, initial, price)
		}
		price := limit == 0 && canMeasure && len(a.nodes) > 1024
		opt, err := copyLink(price)
		if err == nil && opt.size() > 2048 {
			memo.refineSize = opt.size()
			if !price {
				if small, e := link(memo, a, alt, m, false); e == nil && compareImages(small, opt) < 0 {
					return small, nil
				}
				return opt, nil
			}
			// Refinement replaces a permutation only on strict improvement.
			// Equal cost keeps the original order and convention.
			if small, e := copyLink(false); e == nil && compareImages(small, opt) <= 0 {
				return small, nil
			}
			memo.refineSize = 0
		}
		if price {
			return link(memo, a, alt, m, false)
		}
		return opt, err
	}

	if memo != nil && memo.windowLink != nil && (memo.collectBanks == nil || memo.collectBanks.windows) {
		normal, other, initial := copySchedule(&a, alt, m)
		memo.windowLink.link = func(window *searchMemo) (Output, error) {
			defer normal.releaseNodes()
			if other != nil {
				defer other.releaseNodes()
			}
			return finish(window, normal, other, initial)
		}
	}
	if memo != nil && memo.windowLink != nil && memo.windowLink.ready != nil {
		memo.windowLink.ready()
	}
	if !changed && !memo.repriceArithmetic && !memo.rankRegisters {
		return Output{}, errNoGain
	}
	return finish(memo, &a, alt, m)
}

func copySchedule(a, alt *Asm, m Map) (*Asm, *Asm, Map) {
	if alt != nil {
		alt = alt.copyStream()
	}
	m.Interrupts = slices.Clone(m.Interrupts)
	return a.copyStream(), alt, m
}

// Attach addresses and diagnostics only to materialized candidates.
func (a *Asm) finishImage(p *ir.Program, m Map, trap string, img ihex.Image, labels map[string]int, lst string) (Output, error) {
	// The diagnostic linker can measure images beyond device flash.
	// Deployment uses the stricter per-device limit in CheckFlash.
	var last uint32
	for addr := range img {
		last = max(last, addr)
	}
	if last > 0xffff {
		return Output{}, img.Validate([]ihex.Range{{Start: 0, End: 0xffff}})
	}
	m.Code = labels
	if trap != "" {
		box := m.Locations["__c2_output"]
		pc, ok := labels[trap]
		op, present := img[uint32(pc)]
		if !ok || !present || op != 0 || box.Space != place.IDATA {
			return Output{}, fmt.Errorf("invalid semihosting layout")
		}
		m.Semihosting = &target.Semihosting{Breakpoint: pc, Space: "IDATA", Length: box.Address, Buffer: box.Address + 1, Capacity: m.StorageBytes["__c2_output"] - 1}
	}
	for j, irq := range m.Interrupts {
		entry := irq.Handler
		if !irq.FirmwareManaged {
			entry = "@irq." + entry
		}
		for pc := uint32(labels[entry]); img[pc] == 0xc0; pc += 2 {
			m.Interrupts[j].Saved = append(m.Interrupts[j].Saved, int(img[pc+1]))
		}
	}
	m.SourceFiles = map[string]string{}
	m.FunctionBytes = map[string]int{}
	for _, f := range p.Funcs {
		end := "@end." + f.Name
		m.FunctionBytes[f.Name] = labels[end] - labels[f.Name]
		delete(labels, end)
		if f.File != "" {
			m.SourceFiles[f.Name] = f.File
		}
	}
	out := Output{Image: img, Listing: lst, Map: m, shiftCounts: a.shiftCounts}
	if len(img) != 0 {
		out.imageEnd = int(last) + 1
	}
	for _, f := range p.Funcs {
		for pc, i := range f.Code {
			if i.Region != nil && (pc == 0 || f.Code[pc-1].Region != i.Region) {
				end := pc + 1
				for end < len(f.Code) && f.Code[end].Region == i.Region {
					end++
				}
				start, ok := labels[fmt.Sprintf("%s.%d", f.Name, pc)]
				stop := labels[f.Name] + m.FunctionBytes[f.Name]
				if end < len(f.Code) {
					stop = labels[fmt.Sprintf("%s.%d", f.Name, end)]
				}
				if ok && stop > start {
					out.regions = append(out.regions, regionSpan{i.Region.Key, start, stop})
				}
			}
			if i.Trips > 0 {
				start, ok := labels[fmt.Sprintf("%s.%d", f.Name, i.Target)]
				end, found := labels[fmt.Sprintf("%s.%d", f.Name, pc+1)]
				if ok && found && end > start {
					out.loops = append(out.loops, loopSpan{start, end, i.Trips})
				}
			}
		}
	}
	if a.multi {
		out.marks, out.removedTests = a.marks, p.RemovedTests
		out.slotFolds = p.SlotFolds
		out.unreachable = p.Unreachable
		out.traces = p.LoopTraces
	}
	return out, nil
}

// Bytes and words start at R6. Wider results end at R7.
// Non-leaf functions save incoming register arguments before any calls.
func resultReg(t ir.Type) int {
	return 8 - max(2, width(t))
}

func lower(a *Asm, f ir.Func, m Map, data map[string]int, frames map[string]frame, p plan, spaces map[int]spaceMask, borrowed borrowedParams) bool {
	fr := frames[f.Name]
	demand := p.byteDemand(f, spaces)
	// Calling convention rewrites can copy the entry label's location
	// to an inserted argument move. Never inherit the previous function.
	a.Line(0)
	a.Label(f.Name)
	// Enter firmware handlers directly. Keep the saves ahead of
	// the first IR label so loop back edges skip the prologue.
	handler := false
	exitLabel := "@irq.return"
	for _, irq := range m.Interrupts {
		if irq.FirmwareManaged && irq.Handler == f.Name {
			handler = true
			if m.Scheduler != nil && f.Name == m.Scheduler.TickHandler {
				exitLabel = "@tick.return"
			}
			interruptSave(a)
			if m.Scheduler != nil && paged(m) {
				a.emit(opPUSH, 0xa7)
			}
			break
		}
	}
	for j, addr := range fr.params {
		data[paramKey(uint64(j))] = addr
		if j < registerArgs && f.Params[j].IsByte() && addr != argReg(j) {
			a.emit(opMOVDD, addr, argReg(j))
		}
	}
	slots := fr.slots
	begin := len(a.nodes)
	// A constant left shift fills whole low lanes with zeros. A following
	// addition cannot generate a carry in those lanes. Temporaries have
	// one definition, so these facts survive register reuse.
	var lowZeros []uint8
	label := func(pc int) string {
		if p.frames != nil && uint(pc) < uint(len(p.frames.labels)) {
			return p.frames.labels[pc]
		}
		return fmt.Sprintf("%s.%d", f.Name, pc)
	}
	slot := func(id int) int {
		if id < 0 || id >= len(slots) {
			return -1
		}
		if name, ok := p.direct[id]; ok {
			return data[name]
		}
		return slots[id]
	}
	move := func(dst, src, n int) {
		if dst == src {
			return
		}
		// Narrow users can receive the low lanes of an eight-byte
		// result in registers overlapping the source bank R0..R7.
		for j := 0; j < n; j++ {
			k := j
			if dst > src && dst < src+n {
				k = n - 1 - j
			}
			a.emit(opMOVDD, dst+k, src+k)
		}
	}
	for pc := 0; pc < len(f.Code); pc++ {
		i := f.Code[pc]
		a.Line(i.Line)
		if i.Origin != "" {
			// The input code is immutable through assembly. Borrow only
			// nonempty origins, with Line resetting the previous one.
			a.origin = &f.Code[pc].Origin
		}
		if a.multi && i.Optimization != nil {
			if n := len(a.marks); n == 0 || a.marks[n-1] != i.Optimization {
				a.marks = append(a.marks, i.Optimization)
			}
			a.mark = uint32(len(a.marks))
		}
		here := label(pc)
		a.sourceLabel(here)
		if selected, ok := p.at[pc]; ok {
			for pc < selected.end {
				pc++
				a.sourceLabel(label(pc))
			}
			selected.emit(a, data, label)
			continue
		}
		if (i.Op == ir.OpConst || i.Op == ir.OpConv) && fr.immediate[i.Dst] != 0 {
			continue
		}
		d, x, y := slot(i.Dst), slot(i.X), slot(i.Y)
		switch i.Op {
		case ir.OpAddr:
			address(a, m.Locations[i.Name], i.Name, d, x, fr.literals, i.WideIndex)
		case ir.OpIndLoad, ir.OpIndStore:
			mask := spaces[pc]
			page := 0
			literals := fr.literals
			if i.Name != "" {
				literals = nil
				if !i.WideIndex {
					mask &^= wideExternal
					page = m.Locations[i.Name].Address >> 8
				}
			}
			if i.Op == ir.OpIndLoad {
				n := width(f.Temps[i.Dst])
				if i.VAArg && !i.Volatile && i.Atomic == nil {
					n = demand.need[i.Dst]
				}
				indirect(a, here, x, d, n, false, mask, page, literals)
			} else {
				indirect(a, here, y, x, width(f.Temps[i.X]), true, mask, page, literals)
			}
		case ir.OpAsm:
			if i.Name != "" {
				i.InstExtra = &ir.InstExtra{Block: testAndClearBlock(i.Assembly(), byte(m.Locations[i.Name].Address))}
			}
			emitAssembly(a, i, f.Code[pc+1:], fr.scratch, slot)
		case ir.OpAsmOut:
			continue
		case ir.OpNop:
			a.emit(opNOP)
		case ir.OpConst:
			continue
		case ir.OpLoad:
			if _, ok := p.direct[i.Dst]; ok {
				continue
			}
			w := width(f.Temps[i.Dst])
			if n := demand.narrow[i.Name]; n > 0 {
				w = n
			}
			access(a, fr.literals, m.Locations[i.Name], d, -1, w, false, false)
		case ir.OpStore:
			if m.Scheduler != nil && (i.Name == "__switch_request" || i.Name == "__exit_request") {
				// A resumed thread gets its original register image back.
				a.jump(opLCALL, "@"+i.Name)
				a.nodes[len(a.nodes)-1].preservesRegisters = true
				break
			}
			// An incoming wide argument may already occupy its local.
			loc := m.Locations[i.Name]
			if loc.Space != place.DATA || loc.Address != x {
				w := width(f.Temps[i.X])
				if n := demand.narrow[i.Name]; n > 0 {
					w = n
				}
				access(a, fr.literals, loc, x, -1, w, true, false)
			}
		case ir.OpALoad:
			access(a, fr.literals, m.Locations[i.Name], d, x, width(f.Temps[i.Dst]), false, i.WideIndex)
		case ir.OpAStore:
			access(a, fr.literals, m.Locations[i.Name], x, y, width(f.Temps[i.X]), true, i.WideIndex)
		case ir.OpConv:
			n, w := width(f.Temps[i.X]), demand.need[i.Dst]
			move(d, x, min(n, w))
			if w > n {
				if f.Temps[i.X].Signed() {
					a.emit(opMOVAD, x+n-1)
					signMask(a)
					for k := n; k < w; k++ {
						a.emit(opMOVDA, d+k)
					}
				} else {
					for k := n; k < w; k++ {
						a.emit(opMOVDI, d+k, 0)
					}
				}
			}
		case ir.OpParam:
			if d != fr.params[i.Value] {
				move(d, fr.params[i.Value], width(f.Temps[i.Dst]))
			}
		case ir.OpLookup:
			a.jump(opMOVDPTR, i.Name)
			// MOVC adds A to the full DPTR, including carry from DPL.
			// Only the high offset byte needs to be added explicitly.
			if i.WideIndex && !demand.octet[i.X] {
				a.emit(opMOVAD, x+1)
				a.emit(opADD, 0x83)
				a.emit(opMOVDA, 0x83)
			}
			// MOVC replaces A. Keep the byte offset intact across reads,
			// even if the frame reuses its slot for part of the result.
			n := demand.need[i.Dst]
			if x >= d && x < d+n-1 {
				a.emit(opMOVDD, 0xf0, x)
				x = 0xf0
			}
			for k := range n {
				if k > 0 {
					a.emit(opINCDPTR)
				}
				a.emit(opMOVAD, x)
				a.emit(opMOVC)
				a.emit(opMOVDA, d+k)
			}
		case ir.OpAnd, ir.OpOr, ir.OpXor:
			op := [...]opcode{ir.OpAnd: opANL, ir.OpOr: opORL, ir.OpXor: opXRL}[i.Op]
			nx, ny := demand.bitwiseWidths(i)
			if x >= literalBase {
				x, y = y, x
				nx, ny = ny, nx
			}
			for k := range demand.need[i.Dst] {
				// A partially masked word often has several unchanged
				// lanes. Preserve these in place or copy them directly.
				if y >= literalBase && k < nx && k < ny {
					v := fr.literals[y-literalBase+k]
					if (op == opANL && v == 255) || (op != opANL && v == 0) {
						move(d+k, x+k, 1)
						continue
					}
					if (op == opANL && v == 0) || (op == opORL && v == 255) {
						a.emit(opMOVDI, d+k, int(v))
						continue
					}
				}
				switch {
				case k >= nx && k >= ny:
					a.emit(opMOVDI, d+k, 0)
				case k >= nx:
					move(d+k, y+k, 1)
				case k >= ny:
					move(d+k, x+k, 1)
				default:
					a.emit(opMOVAD, x+k)
					a.emit(op, y+k)
					a.emit(opMOVDA, d+k)
				}
			}
		case ir.OpShl, ir.OpShr:
			n := demand.need[i.Dst]
			signed := i.Op == ir.OpShr && f.Temps[i.X].Signed() && !demand.octet[i.X]
			if i.Op == ir.OpShr && !demand.octet[i.X] {
				n = width(f.Temps[i.X])
			}
			count := -1
			if y >= literalBase {
				count = int(fr.literals[y-literalBase])
			}
			if i.Op == ir.OpShl && count >= 8 && count < 8*n {
				if lowZeros == nil {
					lowZeros = make([]uint8, len(f.Temps))
				}
				lowZeros[i.Dst] = uint8(count / 8)
			}
			// Keep a multi-byte loop in place if sliding the input would
			// add moves. A single remaining bit or byte needs no loop.
			// emitShift already handles byte multiples and one bit less.
			if !signed && !i.FastShift && count >= 8 && count%8 != 0 && count%8 != 7 &&
				(x != d || count%8 == 1 || n-count/8 <= 1) {
				if demand.deferWordArithmetic {
					demand.deferred = true
				} else if i.Op == ir.OpShl {
					shiftLeftConstant(a, here, d, x, n, n, count)
					continue
				} else {
					shiftRightConstant(a, here, d, x, n, demand.need[i.Dst], count)
					continue
				}
			}
			if count < 0 && demand.max[i.Y] <= 1 {
				move(d, x, n)
				a.emit(opMOVAD, y)
				a.jump(opJZ, here+".done")
				emitShift(a, here, i.Op, d, d, y, n, demand.need[i.Dst], 1, signed, false)
				a.Label(here + ".done")
			} else if count < 0 && n == 1 && x >= literalBase && demand.max[i.Y] < 8 && i.Op == ir.OpShl && fr.literals[x-literalBase] == 1 {
				// One-hot mask 1 << index. Starting at bit 7 and
				// rotating index+1 times handles zero without a branch.
				a.emit(opMOVAD, y)
				a.emit(opINCA)
				a.emit(opMOVRA, 0)
				a.emit(opMOVAI, 0x80)
				a.Label(here + ".shift")
				a.emit(opRL_A)
				a.jump(opDJNZR0, here+".shift")
				a.emit(opMOVDA, d)
			} else {
				// A register word and a masked count need only two short
				// moves. Larger expansions compete under the speed budget.
				fast := i.FastShift
				if count < 0 {
					fast = demand.max[i.Y] >= 8 && (fast || n == 2 && d < 8 && x < literalBase && demand.max[i.Y] == 15)
				}
				emitShift(a, here, i.Op, d, x, y, n, demand.need[i.Dst], count, signed, fast)
			}
		case ir.OpCall:
			// All argument expressions have finished, including calls
			// that can use the same callee storage as this one.
			for j, arg := range i.Args {
				if borrowed[i.Name][j] {
					continue
				}
				n := width(f.Temps[arg])
				addr := argReg(j)
				if n > 1 || j >= registerArgs {
					addr = frames[i.Name].params[j]
				}
				move(addr, slot(arg), n)
			}
			a.jump(opLCALL, i.Name)
			if i.Dst >= 0 && (!p.folded[i.Dst] || p.direct[i.Dst] != "") {
				move(d, resultReg(f.Temps[i.Dst]), demand.need[i.Dst])
			}
		case ir.OpRet:
			if handler {
				a.jump(opJMP, exitLabel)
			} else {
				move(resultReg(f.Ret), x, width(f.Ret))
				a.emit(opRET)
				if width(f.Ret) > 4 {
					a.nodes[len(a.nodes)-1].callLive = byte(0xff << resultReg(f.Ret))
				}
			}
		case ir.OpJmp:
			if i.Trap() == ir.HaltTrap {
				a.Label("@halt." + here)
			}
			a.jump(opJMP, label(i.Target))
			a.nodes[len(a.nodes)-1].caseFirst = i.CaseFirst
			if i.Trap() != "" {
				a.nodes[len(a.nodes)-1].extra = &nodeExtra{trap: i.Trap()}
			}
		case ir.OpJz:
			a.emit(opMOVAD, x)
			for k := 1; k < demand.need[i.X]; k++ {
				a.emit(opORL, x+k)
			}
			a.jump(opJZ, label(i.Target))
		case ir.OpMul, ir.OpDiv, ir.OpMod:
			n := width(f.Temps[i.X])
			divisor := fr.immediate[i.Y]
			w := demand.need[i.Dst]
			if i.Op == ir.OpMul && w >= 2 {
				if w == n && !demand.octetProduct(i) && !demand.wordProduct(i) && fr.maskProduct(a, here, d, x, y, n) {
					continue
				}
				src, count := fr.productShift(f, i)
				if count > 0 && demand.deferWordArithmetic {
					demand.deferred = true
				} else if count >= 8 || count > 0 && !demand.bytePair(i) {
					shiftLeftConstant(a, here, d, slot(src), demand.need[src], w, count)
					continue
				}
			}
			if i.Op == ir.OpDiv && p.oddDivisor(f, pc) {
				reduction{"mask", 1}.emit(a, i.Op, here, d, x, y, n, w, 0)
				continue
			}
			if r, ok := demand.reductions[i.Dst]; ok {
				r.emit(a, i.Op, here, d, x, y, n, w, divisor)
			} else if demand.bytePair(i) || i.Op == ir.OpMul && w == 1 {
				byteArithmetic(a, i.Op, d, x, y, w, divisor, fr.literals)
			} else if demand.octetProduct(i) {
				upper := demand.max[i.X]
				if demand.octet[i.X] {
					upper = demand.max[i.Y]
					x, y = y, x
				}
				multiplyOctet(a, here, d, x, y, w, upper, fr.literals)
			} else if demand.wordProduct(i) {
				multiplyWord(a, here, d, x, y, w)
			} else if end := p.divPairs[pc]; end != 0 && divisor == 0 && !fr.bank[i.Dst] && demand.narrow[f.Code[pc+1].Name] == 0 && demand.narrow[f.Code[end].Name] == 0 {
				if f.Temps[i.X].Signed() {
					signedDivide(a, i.Op, here, d, x, y, fr.scratch, n, 0, true, demand.max[i.Y]>>(8*n-1) == 0, demand.divisors[i.Dst])
				} else {
					wideArithmetic(a, ir.OpMod, here, d, x, y, fr.scratch, n, demand.divisors[i.Dst])
				}
				q, r := fr.scratch, d
				if i.Op == ir.OpMod {
					q, r = r, q
				}
				for pc < end {
					pc++
					a.sourceLabel(label(pc))
					if store := f.Code[pc]; store.Op == ir.OpStore {
						a.Line(store.Line)
						move(data[store.Name], q, n)
						q = r
					}
				}
			} else if i.Op != ir.OpMul && f.Temps[i.X].Signed() && divisor != 1 {
				signedDivide(a, i.Op, here, d, x, y, fr.scratch, n, divisor, false, demand.max[i.Y]>>(8*n-1) == 0, demand.divisors[i.Dst])
			} else if divisor != 0 {
				divideImmediate(a, i.Op, here, d, x, n, divisor)
			} else {
				if i.Op == ir.OpMul {
					n = w
				}
				if i.Op == ir.OpMul && n == 4 && i.FastMultiply {
					multiplyLong(a, here, fr.scratch, x, y)
					move(d, fr.scratch, n)
				} else if fr.bank[i.Dst] {
					bankLong(a, i.Op, here, d, x, y, fr.scratch)
				} else {
					wideArithmetic(a, i.Op, here, d, x, y, fr.scratch, n, demand.divisors[i.Dst])
				}
			}
		case ir.OpAdd, ir.OpSub:
			if p.sumTests[pc] && demand.bytePair(i) {
				// If the sum overflows it cannot be less than a byte.
				// Otherwise carry is already clear for the subtraction.
				other := slot(f.Code[pc+1].X)
				end := label(f.Code[pc+3].Target)
				for range 3 {
					pc++
					a.sourceLabel(label(pc))
				}
				a.emit(opMOVAD, x)
				a.emit(opADD, y)
				a.jump(opJC, end)
				a.emit(opSUBB, other)
				a.jump(opJNC, end)
				continue
			}
			lo, hi := opADD, opADDC
			n := demand.need[i.Dst]
			if i.Op == ir.OpSub {
				a.emit(opCLR)
				lo, hi = opSUBB, opSUBB
				n = demand.subtractWidth(i)
			}
			start := 0
			if lowZeros != nil && n > 1 && !demand.bytePair(i) {
				start = int(lowZeros[i.Y])
				if i.Op == ir.OpAdd && int(lowZeros[i.X]) > start {
					start = int(lowZeros[i.X])
					x, y = y, x
				}
				if start >= n {
					start = 0
				}
				move(d, x, start)
			}
			a.emit(opMOVAD, x+start)
			a.emit(lo, y+start)
			a.emit(opMOVDA, d+start)
			// The sum of two zero-extended bytes has just one more bit.
			// Save carry directly without materializing either high operand.
			if i.Op == ir.OpAdd && n > 1 && demand.bytePair(i) {
				a.emit(opCLR_A)
				a.emit(opRLC)
				a.emit(opMOVDA, d+1)
				for k := 2; k < n; k++ {
					a.emit(opMOVDI, d+k, 0)
				}
				continue
			}
			for k := start + 1; k < n; k++ {
				a.emit(opMOVAD, x+k)
				a.emit(hi, y+k)
				a.emit(opMOVDA, d+k)
			}
			if n < demand.need[i.Dst] {
				a.emit(opSUBB, acc)
				for k := n; k < demand.need[i.Dst]; k++ {
					a.emit(opMOVDA, d+k)
				}
			}
		case ir.OpLt, ir.OpLe, ir.OpGt, ir.OpGe, ir.OpEq, ir.OpNe:
			end := here + ".end"
			branch := p.folded[i.Dst]
			// Converting a proven zero-or-one value to bool is a copy.
			if !branch && i.Op == ir.OpNe && demand.max[i.X] <= 1 && demand.max[i.Y] == 0 {
				move(d, x, 1)
				if demand.need[i.Dst] > 1 {
					a.emit(opMOVDI, d+1, 0)
				}
				continue
			}
			equality := i.Op == ir.OpEq || i.Op == ir.OpNe
			fromCarry := !branch && !equality
			if fromCarry && demand.deferWordArithmetic {
				demand.deferred = true
				fromCarry = false
			}
			if branch {
				pc++
				a.sourceLabel(label(pc))
				end = label(f.Code[pc].Target)
			} else {
				if !fromCarry {
					a.emit(opMOVDI, d, 0)
				}
				if demand.need[i.Dst] > 1 {
					a.emit(opMOVDI, d+1, 0)
				}
			}
			n := width(f.Temps[i.X])
			if demand.byteComparison(i) {
				n = 1
			}
			if equality {
				equalityJump(a, x, y, n, fr.literals, i.Op == ir.OpEq, here, end)
			} else {
				if i.Op == ir.OpGt || i.Op == ir.OpLe {
					x, y = y, x
				}
				// Signed and unsigned order agree when neither sign bit can be set.
				sign := bound(1) << (8*n - 1)
				signed := f.Temps[i.X].Signed() && !demand.bytePair(i) && (demand.max[i.X] >= sign || demand.max[i.Y] >= sign)
				test := orderedTest(a, x, y, n, signed, fr.literals, i.Op == ir.OpGe || i.Op == ir.OpLe)
				if fromCarry {
					storeComparison(a, d, test)
					continue
				}
				if test != opNone {
					a.jump(test, end)
				}
			}
			if !branch {
				a.emit(opMOVDI, d, 1)
				a.Label(end)
			}
		default:
			panic("unverified instruction: " + i.Op.String())
		}
	}
	for j := range fr.params {
		delete(data, paramKey(uint64(j)))
	}
	useLiterals(a.nodes[begin:], fr.literals)
	// Source labels are emitted in IR order, including every instruction
	// consumed by a fused selector. Mark the resulting machine operations
	// before register promotion and sharing move them.
	if slices.ContainsFunc(f.Code, func(i ir.Inst) bool { return i.Region != nil && (i.Region.Local || i.Region.Memory) }) {
		pc := 0
		var r *ir.SpeedRegion
		for j := begin; j < len(a.nodes); j++ {
			n := &a.nodes[j]
			if n.marker {
				r = f.Code[pc].Region
				pc++
			}
			if r != nil {
				n.localCode = r.Local
				n.hotReg = r.Memory
			}
		}
	}
	a.Label("@end." + f.Name)
	return demand.deferred
}
