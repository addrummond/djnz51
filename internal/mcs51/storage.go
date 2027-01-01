package mcs51

import (
	"fmt"
	"maps"
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
	"github.com/addrummond/djnz51/internal/target"
)

// The placement unit is an entire C object. Members retain declaration
// order and share a space. Scalarized pointer accesses use the same names.
func storageObjects(p *ir.Program, fixed map[string]string) ([]place.Object, map[string][]string, error) {
	// Bind accesses directly to the placement unit and scalar width.
	// A group can have several members with distinct access widths.
	groups := make(map[string]*ir.Object, len(p.Objects))
	for j := range p.Objects {
		o := &p.Objects[j]
		for _, name := range o.Members {
			groups[name] = o
		}
	}
	type binding struct{ index, width int }
	owner := make(map[string]binding, len(p.Globals))
	objects := make([]place.Object, 0, len(p.Globals)+1)
	members := make(map[string][]string, len(p.Globals))
	indexes := make(map[string]int, len(p.Globals))
	for _, g := range p.Globals {
		if _, ok := p.Registers[g.Name]; ok {
			continue
		}
		name := g.Name
		size := width(g.Type)
		bit := p.Bools[name]
		if group := groups[name]; group != nil {
			name, size, bit = group.Name, group.Size, false
		}
		index, seen := indexes[name]
		if !seen {
			index = len(objects)
			indexes[name] = index
			region := p.RAMRegions[name]
			if override := fixed[name]; override != "" {
				if region != "" && override != region {
					return nil, nil, fmt.Errorf("placement of %q conflicts with required %s region", name, region)
				}
				region = override
			}
			space, ok := place.ParseSpace(region)
			if !ok {
				return nil, nil, fmt.Errorf("object %q has unknown fixed space %q", name, region)
			}
			objects = append(objects, place.Object{Name: name, Size: size, Bit: bit, Fixed: space})
		}
		owner[g.Name] = binding{index, width(g.Type)}
		members[name] = append(members[name], g.Name)
	}
	for name := range fixed {
		if _, ok := indexes[name]; !ok {
			return nil, nil, fmt.Errorf("unknown placement object %q", name)
		}
	}
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			switch i.Op {
			case ir.OpLoad, ir.OpStore, ir.OpALoad, ir.OpAStore:
				if b, global := owner[i.Name]; global {
					// Indexed record accesses use the selected field width.
					n := b.width
					if i.Op == ir.OpALoad {
						n = width(f.Temps[i.Dst])
					} else if i.Op == ir.OpAStore {
						n = width(f.Temps[i.X])
					}
					weight := max(1, f.AccessWeight)
					if i.Region != nil && i.Region.Memory {
						weight = max(weight, 1<<(2*i.Region.Level))
					}
					objects[b.index].Accesses += n * weight
				}
			}
		}
	}
	return objects, members, nil
}

var errPlacement = fmt.Errorf("memory placement")
var errDirectOverflow = fmt.Errorf("direct RAM overflow: register bank, frames and stack exceed 128 bytes")

// A spill can prevent direct-only instruction selection and introduce
// temporaries. Reduce the available direct range until frames and stack
// fit the regenerated code. Each retry strictly decreases the bound.
func layout(p *ir.Program, fixed map[string]string) (Map, map[string]frame, map[string]plan, error) {
	return layoutStack(p, fixed, false)
}

func layoutStack(p *ir.Program, fixed map[string]string, upper bool) (Map, map[string]frame, map[string]plan, error) {
	return (*searchMemo)(nil).layoutSearch(p, fixed, upper, 0, bankPlan{}, p)
}

func (memo *searchMemo) layoutSearch(p *ir.Program, fixed map[string]string, upper bool, extra int, banks bankPlan, original *ir.Program) (Map, map[string]frame, map[string]plan, error) {
	return memo.placeCandidate(p, fixed, upper, extra, banks, &overlayPlanner{original: original}, nil)
}
func (memo *searchMemo) placeCandidate(p *ir.Program, fixed map[string]string, upper bool, extra int, banks bankPlan, planner *overlayPlanner, facts []*functionFacts) (Map, map[string]frame, map[string]plan, error) {
	if memo != nil && memo.stats != nil {
		defer memo.stats.placement.measure()()
	}
	var config Map
	if memo != nil {
		config.Target = memo.target
	}
	dev := config.Device()
	if err := checkPriorities(p, dev); err != nil {
		return Map{}, nil, nil, err
	}
	objects, members, err := storageObjects(p, fixed)
	if err != nil {
		return Map{}, nil, nil, err
	}
	facts = memo.placementFacts(p, facts)
	// Each retry moves whole locals to global storage. It preserves
	// their names, types, aliasing, uses and scalar bounds.
	if planner.bounds == nil {
		planner.bounds = memo.analyzeBounds(p, facts)
		planner.unions = unionMembers(p)
		n := len(p.Globals)
		for _, f := range p.Funcs {
			n += len(f.Locals)
		}
		planner.widths = make(map[string]int, n)
		planner.volatile = make(map[string]bool, n)
		add := func(vars []ir.Global) {
			for _, g := range vars {
				planner.widths[g.Name] = width(g.Type)
				planner.volatile[g.Name] = g.Volatile
			}
		}
		add(p.Globals)
		for _, f := range p.Funcs {
			add(f.Locals)
		}
	}
	widths, volatile := planner.widths, planner.volatile
	aliases, bounds := planner.unions, planner.bounds
	over := overlays{slots: objects}
	if p != planner.original {
		over = planner.plan(objects, members, false)
	}
	repacked := over.repack(objects)
	// A required DATA object cannot spill to make room for the stack.
	// Include its footprint when deciding whether to try upper IDATA.
	requiredDirect := 8 * (banks.count() - 1)
	for _, o := range objects {
		if p.RAMRegions[o.Name] == "DATA" {
			requiredDirect += o.Size
		}
	}
	stackSize := 0
	limit := 128
	if p.DirectLimit != 0 {
		limit = p.DirectLimit
	}
	// Reserving an IDATA stack can leave every selector input and frame
	// base unchanged. Keep one allocation local to this placement search.
	var prior map[string]place.Location
	var plans map[string]plan
	var frames map[string]frame
	var m Map
	var base int
	heuristic := over
	for limit >= 8 {
		over := heuristic
		all := over.slots
		if stackSize > 0 {
			all = append(all, place.Object{Name: "#stack", Size: stackSize, Fixed: place.IDATA})
		}
		r, err := place.SolveWithBanks(all, limit, dev.AllocatableXDATA(), banks.count())
		if err != nil {
			if repacked {
				heuristic = planner.plan(objects, members, false)
				repacked = false
				continue
			}
			if over.deferred {
				heuristic = planner.plan(objects, members, true)
				continue
			}
			ok := false
			if memo != nil && memo.exactRAM {
				logical := objects
				if stackSize > 0 {
					logical = append(slices.Clip(objects), all[len(all)-1])
				}
				budget := place.FitBudget{Remaining: 1 << 24}
				over, r, ok = over.fit(&budget, logical, limit, dev.AllocatableXDATA(), banks.count())
				if budget.Exhausted {
					memo.incomplete.Store(true)
				}
				all = over.slots
			}
			if !ok {
				return Map{}, nil, nil, fmt.Errorf("%w: %w", errPlacement, err)
			}
		}
		if memo != nil && memo.bankUse != nil {
			use := memo.bankUse
			if len(use.slots) > 0 || use.first != "" {
				var ok bool
				r, ok = r.RepackDATA(all, banks.count(), use.slots, use.first)
				if !ok {
					return Map{}, nil, nil, errNoGain
				}
			}
		}
		if err := packXData(&r, all, p.XDataLayout, dev.AllocatableXDATA()); err != nil {
			return Map{}, nil, nil, fmt.Errorf("%w: %w", errPlacement, err)
		}
		over.expand(r)
		locations := make(map[string]place.Location, len(p.Registers)+len(widths))
		for name, reg := range p.Registers {
			space := place.SFR
			if reg.Bit {
				space = place.SBIT
			}
			locations[name] = place.Location{Space: space, Address: reg.Address}
		}
		for _, o := range objects {
			loc := r.Locations[o.Name]
			for _, member := range members[o.Name] {
				locations[member] = loc
				if !aliases[member] {
					loc.Address += widths[member]
				}
			}
		}
		for _, f := range p.Funcs {
			// Local addresses depend on frame sizes, but their access
			// instructions are known before assigning frame bases.
			for _, l := range f.Locals {
				locations[l.Name] = place.Location{Space: place.DATA}
			}
		}
		direct := locations
		if len(aliases)+len(over.aliases) > 0 {
			direct = maps.Clone(locations)
			// Keep both views out of direct load forwarding. Member
			// offsets still follow their own struct or union layout.
			for name, root := range over.aliases {
				for _, member := range members[name] {
					delete(direct, member)
				}
				for _, member := range members[root] {
					delete(direct, member)
				}
			}
			for name := range aliases {
				delete(direct, name)
			}
		}
		if len(p.ThreadRoots) > 0 {
			// The switch intrinsics lower to calls. Keep the selector from
			// fusing their stores into direct immediate moves.
			direct = maps.Clone(direct)
			delete(direct, "__switch_request")
			delete(direct, "__exit_request")
		}
		if plans == nil || base != r.DirectEnd || !maps.Equal(prior, direct) {
			prior, base = direct, r.DirectEnd
			if memo.exceedsDirect(p, facts, direct, volatile, bounds, requiredDirect) {
				if memo.stats != nil {
					memo.stats.pressureSkips.Add(1)
				}
				return Map{}, nil, nil, errDirectOverflow
			}
			plans = make(map[string]plan, len(p.Funcs))
			var selected func()
			if memo != nil && memo.stats != nil {
				selected = memo.stats.selection.measure()
			}
			for j, f := range p.Funcs {
				var pl plan
				if facts != nil {
					pl = memo.selectFacts(facts[j], direct, volatile)
				} else {
					pl = selectCode(f, direct, volatile)
				}
				pl.bounds = bounds
				plans[f.Name] = pl
			}
			if selected != nil {
				selected()
			}
			m, frames = planFrames(p, facts).allocate(p, plans, r.DirectEnd, false, banks, 128-extra)
			m.Stack += extra
			m.HelperStack = extra
		}
		reserve := m.RAM - r.DirectEnd
		// An oversized frame needs spilling even with the entire stack
		// in IDATA. Trying the upper stack first can reject an otherwise
		// viable layout when IDATA is reserved for a required object.
		if requiredDirect+reserve > 120 {
			memo.rememberPressure(p, facts, m)
			return Map{}, nil, nil, errDirectOverflow
		}
		if stackSize > 0 {
			m.StackBase = r.Locations["#stack"].Address
		} else if (requiredDirect+reserve+m.Stack > 120 || upper) && m.Stack > 0 && m.Stack <= 128 && len(fixed) == 0 {
			stackSize = m.Stack
			continue
		} else {
			reserve += m.Stack
		}
		if requiredDirect+reserve > 120 {
			return Map{}, nil, nil, errDirectOverflow
		}
		if reserve+r.DirectEnd > 128 {
			limit = 128 - reserve
			continue
		}
		m.Target = config.Target
		m.InlineSeed = memo.seed()
		if s := m.Scheduler; s != nil {
			r.IndirectEnd = s.placeResident(r.IndirectEnd, m.Stack)
			start := r.ExternalEnd
			for j := range s.Slots {
				slot := &s.Slots[j]
				slot.XDATA = start
				r.ExternalEnd = max(r.ExternalEnd, start+slot.Bytes)
				if !s.Exchange {
					start = r.ExternalEnd
				}
			}
			if r.ExternalEnd > dev.AllocatableXDATA() {
				return Map{}, nil, nil, fmt.Errorf("thread stack images exceed XDATA (%d > %d)", r.ExternalEnd, dev.AllocatableXDATA())
			}
		}
		m.Placement = r
		if memo != nil && memo.bankUse != nil {
			m.BankBytes = memo.bankUse.slots
		}
		m.Overlays = over.aliases
		for _, fr := range frames {
			for name, addr := range fr.locals {
				locations[name] = place.Location{Space: place.DATA, Address: addr}
			}
		}
		m.Data = make(map[string]int, len(locations))
		for name, loc := range locations {
			if loc.Space == place.DATA {
				m.Data[name] = loc.Address
			}
		}
		m.Locations = locations
		for _, o := range objects {
			widths[o.Name] = o.Size
			if region := p.RAMRegions[o.Name]; region != "" {
				if m.RAMRegions == nil {
					m.RAMRegions = map[string]string{}
				}
				m.RAMRegions[o.Name] = region
			}
		}
		for _, slot := range over.slots {
			widths[slot.Name] = slot.Size
		}
		m.StorageBytes = widths
		m.StateValues = p.StateValues
		if err := over.check(objects, r); err != nil {
			return Map{}, nil, nil, err
		}
		if err := checkStorageFrames(p, m, all, frames); err != nil {
			return Map{}, nil, nil, err
		}
		return m, frames, plans, nil
	}
	return Map{}, nil, nil, errDirectOverflow
}

// Independently audit physical aliases and call edges before emitting code.
func checkStorage(p *ir.Program, m Map, objects []place.Object) error {
	return checkStorageFrames(p, m, objects, nil)
}

func checkStorageFrames(p *ir.Program, m Map, objects []place.Object, frames map[string]frame) error {
	used := make([]byte, 256+m.Device().AllocatableXDATA())
	if s := m.Scheduler; s != nil && s.Resident {
		for _, slot := range s.Slots[1:] {
			if slot.StackBase < 128 || slot.StackBase+slot.StackBytes > 256 {
				return fmt.Errorf("invalid worker stack")
			}
			for i := range slot.StackBytes {
				used[slot.StackBase+i] = 255
			}
		}
	}
	for _, irq := range m.Interrupts {
		if irq.Bank < 0 || irq.Bank > 3 || 8*(irq.Bank+1) > m.Placement.DirectEnd {
			return fmt.Errorf("invalid bank reservation for %s", irq.Handler)
		}
		for j := 8 * irq.Bank; j < 8*(irq.Bank+1); j++ {
			used[j] = 255
		}
	}
	for name, addr := range m.BankBytes {
		if addr < 8 || addr >= 32 || used[addr] != 255 || m.Placement.Locations[name] != (place.Location{Space: place.DATA, Address: addr}) || m.StorageBytes[name] != 1 {
			return fmt.Errorf("invalid interrupt bank slot for %s", name)
		}
		used[addr] = 0
	}
	for _, o := range objects {
		loc := m.Placement.Locations[o.Name]
		start, end, mask := loc.Address, loc.Address+o.Size, byte(255)
		valid := o.Size > 0 && (o.Fixed == place.Unspecified || o.Fixed == loc.Space)
		switch loc.Space {
		case place.DATA:
			valid = valid && start >= 8 && end <= m.Placement.DirectEnd
		case place.BIT:
			valid = valid && o.Bit && o.Size == 1 && start >= 0 && start < 128
			mask = 1 << uint(start&7)
			start = 32 + start/8
			end = start + 1
			valid = valid && end <= m.Placement.DirectEnd
		case place.IDATA:
			valid = valid && start >= 128 && end <= m.Placement.IndirectEnd && end <= 256
		case place.XDATA:
			c := p.XDataLayout[o.Name]
			valid = valid && (!c.Fixed || c.Address == start) && start%max(1, c.Alignment) == 0
			valid = valid && start >= 0 && end <= m.Placement.ExternalEnd && end <= m.Device().AllocatableXDATA()
			start += 256
			end += 256
		default:
			valid = false
		}
		if !valid {
			return fmt.Errorf("invalid %s allocation for %s", loc.Space, o.Name)
		}
		for j := start; j < end; j++ {
			if used[j]&mask != 0 {
				return fmt.Errorf("overlapping storage at %s", o.Name)
			}
			used[j] |= mask
		}
	}
	for _, f := range p.Funcs {
		end := m.FrameBase[f.Name] + m.Frames[f.Name]
		if m.FrameBase[f.Name] < m.Placement.DirectEnd || end > m.RAM || !stackFits(m) {
			return fmt.Errorf("unsafe frame for %s", f.Name)
		}
		last := m.FrameBase[f.Name]
		// Block liveness depends only on the function. Check actual
		// addresses against the same immutable local group requirements.
		var parts map[string]localPart
		if len(f.Locals) > 0 {
			parts = frames[f.Name].parts
			if parts == nil {
				parts = frameParts(f)
			}
		}
		for _, l := range f.Locals {
			loc := m.Locations[l.Name]
			part := parts[l.Name]
			if part.first != l.Name {
				if loc.Space != place.DATA || loc.Address != m.Locations[part.first].Address+part.offset || loc.Address+width(l.Type) > last {
					return fmt.Errorf("unsafe member %s in %s", l.Name, f.Name)
				}
				continue
			}
			if loc.Space != place.DATA || loc.Address < last || loc.Address+part.size > end {
				return fmt.Errorf("unsafe local %s in %s", l.Name, f.Name)
			}
			last = loc.Address + part.size
		}
		if m.CallFloor != nil {
			end = m.CallFloor[f.Name]
			if end < last || end > m.FrameBase[f.Name]+m.Frames[f.Name] {
				return fmt.Errorf("invalid call floor for %s", f.Name)
			}
		}
		for _, i := range f.Code {
			if i.Op == ir.OpAsm && i.Name != "" && !m.Locations[i.Name].Space.IsBit() {
				return fmt.Errorf("djnz51_test_and_clear requires bit-addressable storage for %s", i.Name)
			}
			if i.Op == ir.OpCall && m.FrameBase[i.Name] < end {
				return fmt.Errorf("overlapping frames: %s calls %s", f.Name, i.Name)
			}
		}
	}
	return checkPreemption(p, m)
}

func initialize(a *Asm, r place.Result, dev target.Profile) {
	// R0 counts down to zero. Before the first call the whole internal
	// range below the last object is free to clear, including R1..R7.
	end := r.DirectEnd
	if r.IndirectEnd > 128 {
		end = r.IndirectEnd
	}
	// On EFM8 the first page of XDATA is on-chip RAM. When the ranges
	// are close, count down through IRAM and up through XDATA together.
	// Limit padding to a quarter of the shorter range so the redundant
	// stores cost less than a second loop. Never pad external bus writes.
	inner, outer := end-1, r.ExternalEnd
	count := max(inner, outer)
	if dev.CIP51() && end > 10 && count < min(256, dev.IRAMBytes) &&
		count <= dev.AllocatableXDATA() && count*4 <= min(inner, outer)*5 {
		a.emit(opMOVDPTR, 0)
		a.emit(opMOVRI, 0, count)
		a.emit(opCLR_A)
		a.Label("@clear")
		a.emit(opMOVAtR0A)
		a.emit(opMOVXAtDPTRA)
		a.emit(opINCDPTR)
		a.jump(opDJNZR0, "@clear")
		return
	}
	if end > 10 {
		a.emit(opMOVRI, 0, end-1)
		a.emit(opCLR_A)
		a.Label("@clear")
		a.emit(opMOVAtR0A)
		a.jump(opDJNZR0, "@clear")
	} else {
		for addr := 8; addr < end; addr++ {
			a.emit(opMOVDI, addr, 0)
		}
	}
	if r.ExternalEnd > 0 {
		a.emit(opMOVDPTR, 0)
		// The partial page comes first. DJNZ leaves R0 at zero, so
		// subsequent iterations each clear a complete 256-byte page.
		if r.ExternalEnd > 256 {
			a.emit(opMOVRI, 1, (r.ExternalEnd+255)>>8)
		}
		a.emit(opMOVRI, 0, r.ExternalEnd&255)
		if end <= 10 { // The internal clear loop leaves A zero.
			a.emit(opCLR_A)
		}
		a.Label("@xclear")
		a.emit(opMOVXAtDPTRA)
		a.emit(opINCDPTR)
		a.jump(opDJNZR0, "@xclear")
		if r.ExternalEnd > 256 {
			a.jump(opDJNZ, "@xclear", 1)
		}
	}
}

// index is a byte displacement, or -1 for a scalar. Wide offsets
// retain both bytes through address formation in DPTR.
func access(a *Asm, literals []byte, loc place.Location, slot, index, n int, store, wide bool) {
	if index >= literalBase {
		loc.Address += int(literals[index-literalBase])
		if wide {
			loc.Address += int(literals[index-literalBase+1]) << 8
		}
		index = -1
	}
	if store && slot >= literalBase && (loc.Space == place.BIT || loc.Space == place.SBIT) {
		if literals[slot-literalBase]&1 == 0 {
			a.emit(opCLRBIT, loc.Address)
		} else {
			a.emit(opSETBIT, loc.Address)
		}
		return
	}
	for k := range n {
		addr := loc.Address + k
		// A constant displacement uses the same address width as a
		// runtime index, including on paths guarded against underflow.
		if loc.Space == place.DATA || loc.Space == place.IDATA {
			addr &= 0xff
		}
		if (loc.Space == place.DATA || loc.Space == place.SFR) && index < 0 {
			if store {
				a.emit(opMOVDD, addr, slot+k)
			} else {
				a.emit(opMOVDD, slot+k, addr)
			}
			continue
		}
		if loc.Space == place.BIT || loc.Space == place.SBIT {
			if store {
				a.emit(opMOVAD, slot)
				a.emit(opMOVCBIT, 0xe0)
				a.emit(opMOVBITC, addr)
			} else {
				a.emit(opCLR_A)
				a.emit(opMOVCBIT, addr)
				a.emit(opRLC)
				a.emit(opMOVDA, slot)
			}
			continue
		}
		external := loc.Space == place.XDATA
		if k == 0 {
			ptr := 0
			if external && a.extended {
				if index < 0 {
					a.emit(opMOVDPTR, addr)
				} else if !wide && addr&255 == 0 {
					// A byte offset cannot carry into a page-aligned base.
					a.emit(opMOVDD, 0x82, index)
					a.emit(opMOVDI, 0x83, addr>>8)
				} else {
					a.emit(opMOVAD, index)
					a.emit(opADDI, addr&255)
					a.emit(opMOVDA, 0x82)
					if wide {
						a.emit(opMOVAD, index+1)
					} else {
						a.emit(opCLR_A)
					}
					a.emit(opADDCI, addr>>8)
					a.emit(opMOVDA, 0x83)
				}
			} else if index >= 0 {
				if external {
					ptr = 0x82
					a.emit(opMOVDI, 0x83, 0)
				}
				a.emit(opMOVAD, index)
				if addr != 0 {
					a.emit(opADDI, addr)
				}
				a.emit(opMOVDA, ptr)
			} else {
				if external {
					ptr = 0x82
					a.emit(opMOVDI, 0x83, 0)
				}
				a.emit(opMOVDI, ptr, addr)
			}
		} else if external {
			a.emit(opINCDPTR)
		} else {
			a.emit(opINC, 0)
		}
		if !external {
			if store {
				if slot >= literalBase {
					a.emit(opMOVAtR0I, int(literals[slot+k-literalBase]))
				} else {
					a.emit(opMOVAtR0D, slot+k)
				}
			} else {
				a.emit(opMOVDAtR0, slot+k)
			}
			continue
		}
		if store {
			a.emit(opMOVAD, slot+k)
			a.emit(opMOVXAtDPTRA)
		} else {
			a.emit(opMOVXAAtDPTR)
			a.emit(opMOVDA, slot+k)
		}
	}
}
