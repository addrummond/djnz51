package mcs51

import (
	"cmp"
	"slices"

	"github.com/addrummond/djnz51/internal/place"
)

// A large view can straddle several smaller reservations. For example,
// two successive pairs of 1400+600 and 1000+1000 bytes fit in 2000 bytes
// even though neither 1000-byte buffer fits inside the 600-byte slot.
// Search separately within each class of eligible memory regions.
func (o *overlays) repack(objects []place.Object) bool {
	if len(o.life) < 3 {
		return false
	}
	var classes [3][]place.Object
	for _, x := range objects {
		if o.life[x.Name] == nil {
			continue
		}
		k := 0
		if x.Size > 128 {
			k = 2
		} else if x.Size > 120 {
			k = 1
		}
		classes[k] = append(classes[k], x)
	}
	changed := false
	for k, group := range classes {
		if len(group) < 3 {
			continue
		}
		extent := 0
		access := 0
		names := map[string]bool{}
		for _, x := range group {
			names[x.Name] = true
			if o.aliases[x.Name] == "" {
				extent += x.Size
			}
			access += x.Accesses
		}
		// Combining across an internal capacity boundary would rule out
		// faster placements available to the individual reservations.
		limit := extent
		if k == 0 {
			limit = min(limit, 121)
		} else if k == 1 {
			limit = min(limit, 129)
		}
		positions, size := o.pack(group, limit)
		if positions == nil {
			continue
		}
		root := []string{"#shared.small", "#shared.upper", "#shared.large"}[k]
		for _, x := range group {
			if x.Size == size {
				root = x.Name
				break
			}
		}
		kept := slices.DeleteFunc(slices.Clone(o.slots), func(x place.Object) bool { return names[x.Name] })
		o.slots = append(kept, place.Object{Name: root, Size: size, Accesses: access})
		for j, x := range group {
			if x.Name == root {
				delete(o.aliases, x.Name)
			} else {
				o.aliases[x.Name] = root
			}
			o.offsets[x.Name] = positions[j]
		}
		changed = true
	}
	return changed
}

// Place objects in the earliest legal gap, exploring orders rather than
// byte addresses. In order of increasing start address any valid layout
// can be reproduced or shifted left. Thus exhausting the orders proves
// optimality. Bound work for larger sets and keep the incumbent on a tie.
func (o overlays) pack(group []place.Object, limit int) ([]int, int) {
	n := len(group)
	// Eight objects have fewer than 110,000 ordered prefixes. For larger
	// graphs cap the search by the cost of scanning a placement prefix.
	budget := 110000 * 8 / max(n, 8)
	// Completing even one order costs n visits. Avoid constructing
	// the quadratic conflict table when no layout can be reached.
	if budget < n {
		return nil, limit
	}
	order := make([]int, n)
	life := make([]*lifetime, n)
	for j, x := range group {
		if x.Size >= limit {
			return nil, limit
		}
		order[j] = j
		life[j] = o.life[x.Name]
	}
	conflict := make([][]bool, n)
	for j, x := range group {
		conflict[j] = make([]bool, n)
		for k, y := range group[:j] {
			if o.graph.conflict(life[j], life[k]) {
				conflict[j][k], conflict[k][j] = true, true
				if x.Size+y.Size >= limit {
					return nil, limit
				}
			}
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(group[b].Size, group[a].Size) })
	// Every pair in a clique must have disjoint storage.
	lower := 0
	var clique []int
	for _, j := range order {
		if !slices.ContainsFunc(clique, func(k int) bool { return !conflict[j][k] }) {
			clique = append(clique, j)
			lower += group[j].Size
		}
	}
	if lower >= limit {
		return nil, limit
	}
	positions := make([]int, n)
	var best []int
	placed := make([]int, 0, n)
	for j := range positions {
		positions[j] = -1
	}
	var visit func(int)
	visit = func(end int) {
		if len(placed) == n {
			limit = end
			best = slices.Clone(positions)
			return
		}
		for _, j := range order {
			if limit == lower || budget <= 0 {
				return
			}
			if positions[j] >= 0 {
				continue
			}
			budget--
			at := 0
			for _, k := range placed {
				if at+group[j].Size <= positions[k] {
					break
				}
				if conflict[j][k] {
					at = max(at, positions[k]+group[k].Size)
				}
			}
			next := max(end, at+group[j].Size)
			if next >= limit {
				continue
			}
			positions[j] = at
			index := len(placed)
			for index > 0 && positions[placed[index-1]] > at {
				index--
			}
			placed = slices.Insert(placed, index, j)
			visit(next)
			placed = slices.Delete(placed, index, index+1)
			positions[j] = -1
		}
	}
	visit(0)
	return best, limit
}
