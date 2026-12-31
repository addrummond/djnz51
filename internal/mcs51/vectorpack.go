package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func (a *Asm) table(t ir.Table) {
	a.Label(t.Name)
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

// A pointer initializer in flash is two DB bytes, even when its target
// moves during branch relaxation or vector packing.
type codeFixup struct {
	base          string
	addend, shift int
}

func (a *Asm) fixTablePointers(entries []ir.AddressInit, m Map) {
	var starts map[string]int
	for _, r := range entries {
		if m.Placement.Locations[r.Destination].Space != place.Unspecified {
			continue
		}
		if starts == nil {
			starts = map[string]int{}
			for j, n := range a.nodes {
				if n.kind == labelNode {
					starts[n.label] = j + 1
				}
			}
		}
		at := starts[r.Destination] + r.Offset
		loc := m.Locations[r.Base]
		size := 2
		if a.far {
			size = 3
		}
		for k := range size {
			n := &a.nodes[at+k]
			if page := ramPage(loc.Space); page != 0 {
				n.args[0] = (a.ramBase(loc) + r.Addend) >> (8 * k) & 255
			} else {
				n.extra = &nodeExtra{fixup: &codeFixup{r.Base, r.Addend, 8 * k}}
			}
		}
	}
}
