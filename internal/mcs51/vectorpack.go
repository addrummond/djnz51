package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func (a *Asm) table(t ir.Table) {
	a.Label(t.Name)
	if a.tableStarts != nil {
		a.tableStarts[t.Name] = len(a.nodes)
	}
	for _, v := range t.Data {
		a.emit(opDB, int(v))
	}
}

// Each reset or interrupt LJMP leaves unreachable bytes up to the next
// declared vector. Choose the largest subset of complete CODE tables that
// fits this gap. Table references use absolute addresses resolved at link.
func (a *Asm) fillVectorGap(tables []ir.Table, room int) []ir.Table {
	if room <= 0 || len(tables) == 0 {
		return tables
	}
	// last[n] records the final table index plus one for a reachable
	// total of n bytes. Descending totals keep each table unique.
	last := make([]int, room+1)
	best := 0
	for i, t := range tables {
		size := len(t.Data)
		if size == 0 {
			continue
		}
		for j := room; j >= size; j-- {
			if last[j] == 0 && (j == size || last[j-size] != 0) {
				last[j] = i + 1
				best = max(best, j)
			}
		}
	}
	if best == 0 {
		return tables
	}
	used := make([]bool, len(tables))
	for best > 0 {
		i := last[best] - 1
		used[i] = true
		a.table(tables[i])
		best -= len(tables[i].Data)
	}
	var rest []ir.Table
	for i, t := range tables {
		if !used[i] {
			rest = append(rest, t)
		}
	}
	return rest
}

// Address constants in RAM are resolved before the linker sees them.
// CODE pointers need final label addresses. Reservations in vector gaps
// need the occupied bytes, since size and end alone cannot prove fit.
func (m Map) measurableData(entries []ir.AddressInit, trial bool) bool {
	for _, e := range entries {
		if ramPage(m.Locations[e.Base].Space) == 0 {
			return false
		}
	}
	if len(m.FixedCode) == 0 {
		return true
	}
	start := 0
	for _, irq := range m.Interrupts {
		start = max(start, irq.Address)
	}
	if trial {
		start = max(start, 0x800)
	}
	return m.flashCeiling() >= start
}

// A pointer initializer in flash is two DB bytes, even when its target
// moves during branch relaxation or vector packing.
type codeFixup struct {
	base          string
	addend, shift int
}

func (a *Asm) fixTablePointers(entries []ir.AddressInit, m Map) {
	for _, r := range entries {
		if m.Placement.Locations[r.Destination].Space != place.Unspecified {
			continue
		}
		at := a.tableStarts[r.Destination] + r.Offset
		loc := m.Locations[r.Base]
		size := 2
		if a.far {
			size = 3
		}
		for k := range size {
			n := &a.nodes[at+k]
			if page := ramPage(loc.Space); page != 0 {
				n.args = byteOperand((a.ramBase(loc) + r.Addend) >> (8 * k) & 255)
			} else {
				n.extra = &nodeExtra{fixup: &codeFixup{r.Base, r.Addend, 8 * k}}
			}
		}
	}
}
