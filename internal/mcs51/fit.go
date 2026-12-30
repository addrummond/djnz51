package mcs51

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/addrummond/djnz51/internal/place"
)

// Retry the logical objects, including the stack, without the heuristic
// grouping. The solver may place sharing candidates in different regions.
func (o overlays) fit(budget *place.FitBudget, objects []place.Object, direct, xdata, banks int) (overlays, place.Result, bool) {
	r, ok := budget.Fit(objects, direct, xdata, banks, func(n string) bool { return o.life[n] != nil }, func(a, b string) bool { return o.graph.conflict(o.life[a], o.life[b]) })
	if !ok {
		return o, r, false
	}
	// Collapse connected ranges only for physical accounting. Preserve
	// each logical location for code generation and the overlap audit.
	ordered := slices.Clone(objects)
	slices.SortFunc(ordered, func(a, b place.Object) int {
		x, y := r.Locations[a.Name], r.Locations[b.Name]
		return cmp.Or(cmp.Compare(x.Space, y.Space), cmp.Compare(x.Address, y.Address), cmp.Compare(b.Size, a.Size), cmp.Compare(a.Name, b.Name))
	})
	o.slots = nil
	o.aliases = map[string]string{}
	o.offsets = map[string]int{}
	for len(ordered) > 0 {
		root := ordered[0]
		loc := r.Locations[root.Name]
		end := loc.Address + root.Size
		k := 1
		for k < len(ordered) {
			x := ordered[k]
			at := r.Locations[x.Name]
			if at.Space != loc.Space || at.Address >= end {
				break
			}
			end = max(end, at.Address+x.Size)
			k++
		}
		if end-loc.Address > root.Size {
			root = place.Object{Name: fmt.Sprintf("#shared.%s.%x", loc.Space, loc.Address), Size: end - loc.Address}
			r.Locations[root.Name] = loc
		}
		for _, x := range ordered[:k] {
			if x.Name != root.Name {
				o.aliases[x.Name] = root.Name
				o.offsets[x.Name] = r.Locations[x.Name].Address - loc.Address
			}
		}
		o.slots = append(o.slots, root)
		ordered = ordered[k:]
	}
	return o, r, true
}
