package listing

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/place"
)

type memoryMap struct {
	Regions            []region
	StackPath          []string
	Stack, HelperStack int
	Scheduler          *mcs51.Scheduler
	Interrupts         []mcs51.Interrupt
}

type region struct {
	Name           string
	Capacity, Used int
	Blocks         []block
}

type block struct {
	Start, Size int
	Name, Kind  string
}

func (r *region) add(start, size int, name, kind string) {
	if size > 0 {
		r.Blocks = append(r.Blocks, block{start, size, name, kind})
	}
}

// Only physical regions have capacities. The other tables describe views
// into those bytes or peripheral aliases and can contain overlapping ranges.
func (r *region) finish(base int) {
	slices.SortFunc(r.Blocks, func(a, b block) int {
		return cmp.Or(cmp.Compare(a.Start, b.Start), cmp.Compare(a.Name, b.Name))
	})
	if r.Capacity == 0 {
		return
	}
	allocated := r.Blocks
	r.Blocks = nil
	next := base
	for _, b := range allocated {
		r.add(next, b.Start-next, "Free", "")
		r.Blocks = append(r.Blocks, b)
		r.Used += b.Size
		next = b.Start + b.Size
	}
	r.add(next, base+r.Capacity-next, "Free", "")
}

func buildMemory(m mcs51.Map, rows []instruction) memoryMap {
	data := region{Name: "DATA", Capacity: 128}
	upper := region{Name: "IDATA", Capacity: 128}
	external := region{Name: "XDATA", Capacity: m.Device().AllocatableXDATA()}
	bits := region{Name: "BIT"}
	frames := region{Name: "Frames"}
	locals := region{Name: "Frame slots"}
	shared := region{Name: "Shared slots"}
	roots := map[string]bool{}
	for _, root := range m.Overlays {
		roots[root] = true
	}
	sfr := region{Name: "SFR"}
	sbit := region{Name: "SBIT"}
	data.add(0, 8, "Register bank 0", "CPU registers R0–R7")
	seen := map[int]bool{0: true}
	for _, irq := range m.Interrupts {
		if !seen[irq.Bank] {
			data.add(irq.Bank*8, 8, fmt.Sprintf("Register bank %d", irq.Bank), fmt.Sprintf("Priority %d", irq.Priority))
			seen[irq.Bank] = true
		}
	}
	backing := map[int]bool{}
	for name, loc := range m.Placement.Locations {
		if addr, ok := m.BankBytes[name]; ok {
			shared.add(addr, 1, name, fmt.Sprintf("Register bank %d · R%d", addr/8, addr%8))
			continue
		}
		if name == "#stack" {
			continue
		}
		at := loc.Address
		if root := m.Overlays[name]; root != "" {
			shared.add(at, m.StorageBytes[name], name, loc.Space.String()+" · reuses "+root)
			continue
		}
		if roots[name] {
			shared.add(at, m.StorageBytes[name], name, loc.Space.String()+" · entire reservation")
		}
		if loc.Space == place.BIT {
			addr := 0x20 + at/8
			if !backing[addr] {
				data.add(addr, 1, "Packed booleans", "BIT")
				backing[addr] = true
			}
			bits.add(at, 1, name, fmt.Sprintf("DATA 0x%02X.%d", addr, at%8))
			continue
		}
		target := &data
		switch loc.Space {
		case place.IDATA:
			target = &upper
		case place.XDATA:
			target = &external
		}
		kind := ""
		if roots[name] {
			kind = "Shared slot · "
		} else if _, ok := m.PointerBytes[name]; ok {
			kind = "Compact pointer · "
		}
		if space := m.RAMRegions[name]; space != "" {
			kind += "Requires " + space
		} else {
			kind += "Compiler chose " + target.Name
		}
		if name == "__c2_output" && m.Semihosting != nil {
			kind = fmt.Sprintf("Semihosted output · %d bytes plus 1 length byte", m.Semihosting.Capacity)
		}
		target.add(at, m.StorageBytes[name], name, stateDescription(m, name)+kind)
	}
	start := m.Placement.DirectEnd
	if s := m.Scheduler; s != nil {
		image := "Thread stack image and length"
		if s.Resident {
			image = "Saved stack pointer and shared frames"
			for _, slot := range s.Slots[1:] {
				upper.add(slot.StackBase, slot.StackBytes, slot.Root+" stack", "Resident calls, switch state and nested interrupts")
			}
		}
		if s.Exchange {
			external.add(s.Slots[0].XDATA, max(s.Slots[0].Bytes, s.Slots[1].Bytes), "Suspended thread", "Exchanged with the active thread on each switch")
		} else {
			for _, slot := range s.Slots {
				external.add(slot.XDATA, slot.Bytes, slot.Root, image)
			}
		}
		data.add(s.Remaining, 2, "Scheduler", "Time slice and switch guard")
		data.add(start, s.Remaining-start, "Thread frames", "Local variables and temporary values")
		start = s.Busy + 1
	}
	if start < m.RAM {
		data.add(start, m.RAM-start, "Function frames", "Local variables and temporary values")
	}
	if m.StackBase > 0 {
		upper.add(m.StackBase, m.Stack, "Hardware stack", "Reserved for calls and saved state")
	} else {
		data.add(m.RAM, m.Stack, "Hardware stack", "Reserved for calls and saved state")
	}
	for name, n := range m.Frames {
		frames.add(m.FrameBase[name], n, name, "DATA")
	}
	for name, loc := range m.Locations {
		switch loc.Space {
		case place.SFR:
			sfr.add(loc.Address, m.StorageBytes[name], name, "Register")
		case place.SBIT:
			sbit.add(loc.Address, 1, name, fmt.Sprintf("SFR 0x%02X.%d", loc.Address&^7, loc.Address%8))
		case place.DATA:
			if loc.Address >= m.Placement.DirectEnd {
				kind := "Function storage"
				switch {
				case strings.HasPrefix(name, "@spill."):
					kind = "Value saved from a register"
				case strings.HasPrefix(name, "@conditional."):
					kind = "Conditional expression result"
				}
				locals.add(loc.Address, m.StorageBytes[name], name, stateDescription(m, name)+kind)
			}
		}
	}
	result := memoryMap{Scheduler: m.Scheduler, StackPath: m.StackPath, Stack: m.Stack, HelperStack: m.HelperStack, Interrupts: m.Interrupts}
	for _, r := range []region{data, upper, external, codeRegion(m, rows), bits, frames, locals, shared, sfr, sbit} {
		if r.Capacity == 0 && len(r.Blocks) == 0 {
			continue
		}
		base := 0
		if r.Name == "IDATA" {
			base = 128
		}
		r.finish(base)
		result.Regions = append(result.Regions, r)
	}
	return result
}

// Follow the final listing so vector gaps, split tables and outlined code
// are accounted for even when there is no function symbol at the address.
func codeRegion(m mcs51.Map, rows []instruction) region {
	r := region{Name: "CODE", Capacity: m.Device().FlashBytes}
	labels := map[int]string{}
	for _, name := range mcs51.SortedSymbols(m.Code) {
		pc := m.Code[name]
		if labels[pc] == "" {
			labels[pc] = name
		}
	}
	labels[0] = "Reset vector"
	for _, irq := range m.Interrupts {
		labels[irq.Address] = "Vector · " + irq.Handler
	}
	for _, row := range rows {
		name, kind := row.Owner, "Function"
		if name == "" {
			kind = "Shared code"
			if strings.HasPrefix(row.Op, "DB ") {
				kind = "Constant data"
			}
			name = labels[row.PC]
		}
		size := 1 + strings.Count(row.Bytes, " ")
		if len(r.Blocks) > 0 {
			prev := &r.Blocks[len(r.Blocks)-1]
			if prev.Start+prev.Size == row.PC && prev.Kind == kind && (name == "" || name == prev.Name) {
				prev.Size += size
				continue
			}
		}
		if name == "" {
			name = "—"
		}
		r.add(row.PC, size, name, kind)
	}
	// Keep the original symbol boundaries when describing compiler-generated code.
	for i := range r.Blocks {
		b := &r.Blocks[i]
		if b.Kind != "Shared code" {
			continue
		}
		switch {
		case b.Start == 0 || strings.HasPrefix(b.Name, "Vector · "):
			b.Kind = "Jump to handler"
			if b.Start == 0 {
				b.Kind = "Jump to startup code"
			}
		case b.Name == "@start":
			b.Kind = "Program startup"
		case b.Name == "@clear":
			b.Kind = "Clear internal RAM"
		case b.Name == "@xclear":
			b.Kind = "Clear XDATA"
		case strings.HasPrefix(b.Name, "@outline."):
			b.Kind = "Repeated instructions factored into a helper"
		case strings.HasPrefix(b.Name, "@local."):
			b.Kind = "Internal label"
		}
	}
	for name, b := range m.FixedCode {
		r.add(b.Address, b.Size, name, "External CODE")
	}
	return r
}

func stateDescription(m mcs51.Map, name string) string {
	values := m.StateValues[name]
	if len(values) == 0 {
		return ""
	}
	var pairs []string
	for code, value := range values {
		pairs = append(pairs, fmt.Sprintf("%d → %d", value, code))
	}
	return "Compact state (source → byte) · " + strings.Join(pairs, ", ") + " · "
}
