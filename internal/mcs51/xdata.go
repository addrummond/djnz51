package mcs51

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// Repack physical slots before overlay aliases and member addresses are
// expanded. Reserve fixed intervals first, then fill gaps in decreasing
// alignment and size order. Ordinary builds retain the solver's layout.
func packXData(r *place.Result, slots []place.Object, constraints map[string]ir.XDataLayout, capacity int) error {
	if len(constraints) == 0 {
		return nil
	}
	var objects []place.Object
	for _, o := range slots {
		if r.Locations[o.Name].Space == place.XDATA {
			objects = append(objects, o)
		}
	}
	slices.SortFunc(objects, func(a, b place.Object) int {
		x, y := constraints[a.Name], constraints[b.Name]
		if x.Fixed != y.Fixed {
			if x.Fixed {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(y.Alignment, x.Alignment), cmp.Compare(b.Size, a.Size), cmp.Compare(a.Name, b.Name))
	})
	occupied := make([]string, capacity)
	r.ExternalEnd = 0
	for _, o := range objects {
		c := constraints[o.Name]
		mask := max(1, c.Alignment) - 1
		at := c.Address
		for {
			if at > capacity-o.Size {
				return fmt.Errorf("XDATA placement of %q exceeds %d bytes", o.Name, capacity)
			}
			conflict := slices.IndexFunc(occupied[at:at+o.Size], func(s string) bool { return s != "" })
			if conflict < 0 {
				break
			}
			if c.Fixed {
				return fmt.Errorf("xdata_at object %q overlaps %q", o.Name, occupied[at+conflict])
			}
			at = (at + conflict + 1 + mask) &^ mask
		}
		for j := at; j < at+o.Size; j++ {
			occupied[j] = o.Name
		}
		r.Locations[o.Name] = place.Location{Space: place.XDATA, Address: at}
		r.ExternalEnd = max(r.ExternalEnd, at+o.Size)
	}
	return nil
}
