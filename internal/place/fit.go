package place

import (
	"cmp"
	"slices"
)

// FitBudget bounds an individual placement proof independently of scheduling.
// A failed search with Exhausted set says nothing about feasibility.
type FitBudget struct {
	Remaining int
	Exhausted bool
}

func (b *FitBudget) spend(cost int) bool {
	if cost > b.Remaining {
		b.Exhausted = true
		return false
	}
	b.Remaining -= cost
	return true
}

// Fit searches for any feasible assignment after normal placement fails.
// Inputs are validated placement objects. Reusable objects may overlap
// unless conflict reports that their lifetimes intersect. All other
// objects require dedicated storage.
func (budget *FitBudget) Fit(objects []Object, direct, xdata, banks int, reusable func(string) bool, conflict func(string, string) bool) (Result, bool) {
	start := banks * 8
	if banks < 1 || banks > 4 || direct < start || direct > dataMax || xdata < 0 {
		return Result{}, false
	}
	var fixedBits, optional, plain, shared []Object
	seen := map[string]bool{}
	for _, x := range objects {
		if x.Name == "" || seen[x.Name] || x.Size <= 0 || x.Accesses < 0 || x.Bit && x.Size != 1 || x.Fixed == BIT && !x.Bit {
			return Result{}, false
		}
		seen[x.Name] = true
		switch {
		case x.Fixed == BIT:
			fixedBits = append(fixedBits, x)
		case x.Fixed == Unspecified && x.Bit:
			optional = append(optional, x)
		case x.Fixed == Unspecified && reusable(x.Name):
			shared = append(shared, x)
		default:
			plain = append(plain, x)
		}
	}
	if len(shared) > 4096 || !budget.spend(len(shared)*len(shared)) {
		budget.Exhausted = true
		return Result{}, false
	}
	slices.SortStableFunc(shared, bySize)
	// Objects conflicting with every other view are ordinary allocations.
	var views []Object
	for _, x := range shared {
		if slices.ContainsFunc(shared, func(y Object) bool { return x.Name != y.Name && !conflict(x.Name, y.Name) }) {
			views = append(views, x)
		} else {
			plain = append(plain, x)
		}
	}
	edges := make([][]bool, len(views))
	for j, x := range views {
		edges[j] = make([]bool, len(views))
		for k, y := range views[:j] {
			edges[j][k] = conflict(x.Name, y.Name)
			edges[k][j] = edges[j][k]
		}
	}
	// Optional bits are interchangeable one-byte objects. For a chosen
	// number of backing bytes, filling all available bits can only help.
	capacity := bitCapacity(direct)
	if len(fixedBits) > capacity {
		return Result{}, false
	}
	maxBits := min(capacity, len(fixedBits)+len(optional))
	for bytes := (maxBits + 7) / 8; bytes >= (len(fixedBits)+7)/8; bytes-- {
		count := min(bytes*8, maxBits) - len(fixedBits)
		items := slices.Concat(plain, optional[count:])
		slices.SortStableFunc(items, bySize)
		low, high := bitByteStart, min(direct, 48)-bytes
		if bytes == 0 {
			low, high = direct, direct
		}
		for base := low; base <= high; base++ {
			s := fitSearch{budget: budget, plain: items, views: views, edges: edges, free: [4]int{base - start, direct - base - bytes, 128, xdata},
				failed: map[fitState]bool{}, addr: map[string]Location{}, placed: make([]bool, len(views))}
			s.next = [4]int{start, base + bytes, 128, 0}
			// Bound the space needed by a set of simultaneously live objects.
			var clique []int
			for j, x := range views {
				if !slices.ContainsFunc(clique, func(k int) bool { return !edges[j][k] }) {
					clique = append(clique, j)
					s.minimum += x.Size
				}
			}
			for _, x := range items {
				s.minimum += x.Size
			}
			if s.minimum > s.free[0]+s.free[1]+128+xdata || !s.assign(0) {
				if budget.Exhausted {
					return Result{}, false
				}
				continue
			}
			for j, x := range slices.Concat(fixedBits, optional[:count]) {
				s.addr[x.Name] = Location{BIT, (base-bitByteStart)*8 + j}
			}
			r := Result{Locations: s.addr, DirectEnd: start, IndirectEnd: 128}
			if bytes > 0 {
				r.DirectEnd = base + bytes
			}
			for _, x := range objects {
				l := s.addr[x.Name]
				r.Cost += x.Accesses * accessWeight[l.Space]
				end := l.Address + x.Size
				switch l.Space {
				case DATA:
					r.DirectEnd = max(r.DirectEnd, end)
				case IDATA:
					r.IndirectEnd = max(r.IndirectEnd, end)
				case XDATA:
					r.ExternalEnd = max(r.ExternalEnd, end)
				}
			}
			return r, true
		}
	}
	return Result{}, false
}

func bySize(a, b Object) int { return cmp.Or(cmp.Compare(b.Size, a.Size), cmp.Compare(a.Name, b.Name)) }

var bins = [4]Space{DATA, DATA, IDATA, XDATA}

type fitState struct {
	index int
	free  [4]int
}
type fitSearch struct {
	budget       *FitBudget
	plain, views []Object
	edges        [][]bool
	free, next   [4]int
	failed       map[fitState]bool
	addr         map[string]Location
	placed       []bool
	minimum      int
}

// Within each uninterrupted range all dedicated objects can slide to the
// front. Their order has no bearing on how much space the views can use.
func (s *fitSearch) assign(index int) bool {
	if !s.budget.spend(1) {
		return false
	}
	state := fitState{index, s.free}
	if s.failed[state] {
		return false
	}
	if index == len(s.plain) {
		if s.arrange(0, 0, nil) {
			return true
		}
	} else {
		x := s.plain[index]
		for j, space := range bins {
			if x.Fixed != Unspecified && x.Fixed != space || x.Size > s.free[j] {
				continue
			}
			s.addr[x.Name] = Location{space, s.next[j]}
			s.next[j] += x.Size
			s.free[j] -= x.Size
			if s.assign(index + 1) {
				return true
			}
			s.next[j] -= x.Size
			s.free[j] += x.Size
		}
	}
	if len(s.failed) < 1<<17 {
		s.failed[state] = true
	}
	return false
}

type fitView struct{ index, start, end int }

// In a left-justified solution each view starts at zero or at the end
// of a conflicting predecessor. Enumerate in start order, breaking ties
// by index. Closing a range leaves all remaining views for later ranges.
func (s *fitSearch) arrange(bin, done int, row []fitView) bool {
	if !s.budget.spend(1 + len(s.views)) {
		return false
	}
	if done == len(s.views) {
		return true
	}
	if bin == len(bins) {
		return false
	}
	// A remaining object which cannot fit in any later range is
	// mandatory here. Its earliest start can only increase. Prune
	// immediately if even the current prefix leaves too little room.
	canClose := true
	later := 0
	for _, size := range s.free[bin+1:] {
		later = max(later, size)
	}
	for j, x := range s.views {
		if s.placed[j] || x.Size <= later {
			continue
		}
		canClose = false
		if x.Size > s.free[bin] {
			return false
		}
		for _, v := range row {
			if s.edges[j][v.index] && v.end+x.Size > s.free[bin] {
				return false
			}
		}
	}
	for j, x := range s.views {
		if s.placed[j] {
			continue
		}
		at := 0
		for _, v := range row {
			if s.edges[j][v.index] {
				at = max(at, v.end)
			}
		}
		if len(row) > 0 {
			last := row[len(row)-1]
			if at < last.start || at == last.start && j < last.index {
				continue
			}
		}
		if at+x.Size > s.free[bin] {
			continue
		}
		s.placed[j] = true
		s.addr[x.Name] = Location{bins[bin], s.next[bin] + at}
		if s.arrange(bin, done+1, append(row, fitView{j, at, at + x.Size})) {
			return true
		}
		s.placed[j] = false
		if s.budget.Exhausted {
			return false
		}
	}
	return canClose && s.arrange(bin+1, done, nil)
}
