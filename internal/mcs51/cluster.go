package mcs51

import (
	"slices"
	"strings"
	"sync"
)

// Keep each routine contiguous, including all local branch targets and
// source markers. The estimated offsets use the latest assembly's widths.
type routine struct {
	position   int // Mutable order during insertion sweeps.
	body       []node
	addr, size int
	calls      []pageCall
	indexed    bool
	bins       [32]uint16
}

// Each endpoint stores its own offset first. Page equality is symmetric,
// so scoring a move needs neither the direction nor a second owner pointer.
type pageCall struct {
	other         *routine
	local, remote int
}

func (r *routine) connect(other *routine, after, offset int) {
	r.calls = append(r.calls, pageCall{other, after, offset})
	other.calls = append(other.calls, pageCall{r, offset, after})
}

// Index only routines with enough edges to amortize sorting. Each
// bucket starts at the first endpoint at or beyond a 64-byte boundary.
// Calls use the return PC, which can be exactly at the end of the body.
func (r *routine) indexCalls() {
	r.indexed = len(r.calls) >= 16 && len(r.calls) <= 65535 && r.size < 2048
	if !r.indexed {
		return
	}
	slices.SortFunc(r.calls, func(a, b pageCall) int { return a.local - b.local })
	j := 0
	for k := 0; k <= r.size>>6; k++ {
		for j < len(r.calls) && r.calls[j].local < k<<6 {
			j++
		}
		r.bins[k] = uint16(j)
	}
}

func (r *routine) indexAt(offset int) int {
	if offset <= 0 {
		return 0
	}
	if offset > r.size {
		return len(r.calls)
	}
	i := int(r.bins[offset>>6])
	for i < len(r.calls) && r.calls[i].local < offset {
		i++
	}
	return i
}

// The score counts calls that fit a two-byte ACALL. Update only the
// edges incident to a moved routine. A sweep over all permutations of
// one routine's position takes O(routines + calls + routines * degree).
func (r *routine) move(delta int) int {
	lo, hi := min(r.addr, r.addr+delta), max(r.addr, r.addr+delta)
	first, last := lo>>11, (hi+r.size)>>11
	if first == last {
		r.addr += delta
		return 0
	}
	calls := r.calls
	// Across one page boundary only offsets in [boundary-hi, boundary-lo)
	// change page. Larger moves can cross multiple boundaries.
	if r.indexed && last == first+1 {
		boundary := (first + 1) << 11
		calls = calls[r.indexAt(boundary-hi):r.indexAt(boundary-lo)]
	}
	gain := 0
	for _, c := range calls {
		local := r.addr + c.local
		page := (c.other.addr + c.remote) >> 11
		gain += int(boolValue((local+delta)>>11 == page)) - int(boolValue(local>>11 == page))
	}
	r.addr += delta
	return gain
}

// Try every insertion point for each routine. Keep the current order
// on ties. A swap moves the two endpoints separately so a call between
// the swapped routines is accounted for exactly once.
func orderRoutines(order []*routine) bool {
	// Leave the order intact while probing. Inside a single page both
	// endpoints of every affected edge keep their page number. Skip whole
	// groups of such neighbours, recording only displacements which could
	// affect a later score. Commit just the winning insertion.
	for i, r := range order {
		r.position = i
		r.indexCalls()
	}
	// A complete sweep visits many neighbours wholly inside one page.
	// Index the leftmost start and rightmost end on each occupied page.
	// Committed moves alone can change these extrema. A negative layout
	// bias can put the first start just below address zero.
	if len(order) < 2 {
		return false
	}
	base := order[0].addr >> 11
	last := order[len(order)-1]
	pages := ((last.addr + last.size) >> 11) - base + 1
	type extent struct{ left, right int }
	var local [34]extent
	bounds := local[:]
	if pages > len(bounds) {
		bounds = make([]extent, pages)
	}
	index := func() {
		prev := -1
		for i, r := range order {
			start := (r.addr >> 11) - base
			if start != prev {
				bounds[start].left = i
				prev = start
			}
			bounds[((r.addr+r.size)>>11)-base].right = i
		}
	}
	index()
	// Most sweeps cross only a few page boundaries. Keep the displaced
	// neighbours on the stack, growing only for unusually large moves.
	var displaced [128]*routine
	shifted := displaced[:0]
	// Once a position's score is known, restore it by sliding the
	// intervening routines without walking their call edges again.
	slide := func(from, to int) {
		r := order[from]
		for from < to {
			next := order[from+1]
			next.addr -= r.size
			r.addr += next.size
			next.position = from
			order[from] = next
			from++
		}
		for from > to {
			prev := order[from-1]
			prev.addr += r.size
			r.addr -= prev.size
			prev.position = from
			order[from] = prev
			from--
		}
		r.position = to
		order[to] = r
	}
	score := 0
	original := slices.Clone(order)
	for pass := 0; pass < 3; pass++ {
		prev := score
		for _, r := range original {
			start := r.position
			best, at := score, start
			// Scan left in reverse order. Among strict improvements
			// prefer the leftmost position, keeping the original on ties.
			origin := r.addr
			value := score
			for i := start - 1; i >= 0; i-- {
				page := (r.addr + r.size) >> 11
				if order[i].addr>>11 == page {
					i = bounds[page-base].left
					r.addr = order[i].addr
				} else {
					prev := order[i]
					value += prev.move(r.size)
					value += r.move(-prev.size)
					shifted = append(shifted, prev)
				}
				if value > score && value >= best {
					best, at = value, i
				}
			}
			for _, v := range shifted {
				v.addr -= r.size
			}
			shifted = shifted[:0]
			r.addr = origin
			value = score
			for i := start + 1; i < len(order); i++ {
				next := order[i]
				if r.addr>>11 == (next.addr+next.size)>>11 {
					i = bounds[(r.addr>>11)-base].right
					r.addr = order[i].addr + order[i].size - r.size
					continue
				}
				value += r.move(next.size)
				value += next.move(-r.size)
				shifted = append(shifted, next)
				if value > best {
					best, at = value, i
				}
			}
			for _, v := range shifted {
				v.addr += r.size
			}
			shifted = shifted[:0]
			r.addr = origin
			if start != at {
				slide(start, at)
				index()
			}
			score = best
		}
		if score == prev {
			break
		}
	}
	return score > 0
}

type pendingCall struct {
	from  *routine
	index int
}

// A placement search repeatedly rebuilds the graph in different orders.
// Keep adjacency lists with their slots. Only body and names can retain
// references to the input assembly after a search.
type clusterScratch struct {
	edges []pendingCall
	names map[string]*routine
	byID  []*routine
	slots []*routine
	tail  []int
}

var clusterBuffers sync.Pool

func borrowCluster() *clusterScratch {
	if b, _ := clusterBuffers.Get().(*clusterScratch); b != nil {
		return b
	}
	return &clusterScratch{names: make(map[string]*routine)}
}

func (b *clusterScratch) release() {
	clear(b.names)
	b.byID = b.byID[:0]
	for _, r := range b.slots {
		r.body = nil
	}
	clusterBuffers.Put(b)
}

// The compiler emits startup, complete functions, interrupt wrappers,
// tables and leaf helpers. Helpers can also occur between functions.
// Keep startup in place and preserve fallthrough to a nonreturning main.
func (b *clusterScratch) clusterCalls(memo *searchMemo, a *Asm, labels pageSymbols, halt, tails bool, bias int, out *Asm) *Asm {
	names := b.names
	// Packed orders already bind each transfer to a numbered label.
	// Only the routine owning that label changes between permutations.
	byID := b.byID
	if len(byID) > 0 {
		clear(byID)
	} else {
		clear(names)
		for i := range a.nodes {
			n := &a.nodes[i]
			if n.kind == labelNode && strings.HasPrefix(n.label, "@end.") {
				names[strings.TrimPrefix(n.label, "@end.")] = nil
			}
		}
	}
	bind := func(n *node, r *routine) {
		if len(byID) > 0 {
			byID[n.symbol] = r
		} else {
			names[n.label] = r
		}
	}
	entry := func(n *node) bool {
		if len(byID) > 0 {
			return n.pageEntry
		}
		_, ok := names[n.label]
		return ok
	}
	routines := b.slots[:0]
	prefixEnd := 0
	b.edges = b.edges[:0]
	b.tail = b.tail[:0]

	for i := 0; i < len(a.nodes); {
		n := &a.nodes[i]
		helper := n.kind == labelNode && helperLabel(n.label)
		if n.kind != labelNode || !helper && !entry(n) {
			if len(routines) == 0 {
				prefixEnd = i + 1
			} else {
				b.tail = append(b.tail, i)
			}
			i++
			continue
		}
		if len(routines) == len(b.slots) {
			b.slots = append(b.slots, new(routine))
		}
		routines = b.slots[:len(routines)+1]
		r := routines[len(routines)-1]
		start := i
		begin := labels.pcs[i]
		*r = routine{addr: begin, calls: r.calls[:0]}
		bind(n, r)
		i++
		for i < len(a.nodes) {
			m := &a.nodes[i]
			if m.kind == orgNode {
				return nil
			}
			if helper && m.kind == labelNode {
				table := i+1 < len(a.nodes) && a.nodes[i+1].op == opDB
				if entry(m) || helperLabel(m.label) || strings.HasPrefix(m.label, "@irq.") || table {
					break
				}
			}
			if m.kind == instructionNode && (m.op == opCALL || m.op == opJMP) {
				b.edges = append(b.edges, pendingCall{r, i})
			}
			if tails && m.kind == labelNode && strings.HasPrefix(m.label, "@tail.") {
				bind(m, r)
			}
			i++
			if !helper && m.kind == labelNode && strings.HasPrefix(m.label, "@end.") && m.label[len("@end."):] == n.label {
				break
			}
		}
		r.body = a.nodes[start:i]
		r.size = labels.pcs[i-1] - begin
		if v := &a.nodes[i-1]; v.kind == instructionNode {
			r.size += v.width()
		}
	}
	// Compute offsets while every routine still has its measured PC.
	// The last node of a helper can be an instruction, so its width
	// was included separately when closing the body above.
	for _, edge := range b.edges {
		r := edge.from
		n := &a.nodes[edge.index]
		var k *routine
		if len(byID) > 0 {
			k = byID[n.symbol]
		} else {
			k = names[n.label]
		}
		if k != nil && k != r {
			r.connect(k, labels.pcs[edge.index]-r.addr+2, labels.address(n)-k.addr)
		}
	}
	// Score contiguous routine bodies starting at the biased origin.
	// Data outside those bodies moves to the tail of the new order.
	for j, r := range routines {
		if j > 0 {
			prev := routines[j-1]
			r.addr = prev.addr + prev.size
		} else {
			r.addr += bias
		}
	}
	pinned := 0
	if !halt && len(routines) > 0 && routines[0].body[0].label == "main" {
		prefixEnd += len(routines[0].body)
		pinned = 1
	}
	if len(routines)-pinned < 2 {
		return nil
	}
	var done func()
	if memo != nil && memo.stats != nil {
		done = memo.stats.orderSearch.measure()
	}
	changed := orderRoutines(routines[pinned:])
	if done != nil {
		done()
	}
	if !changed {
		return nil
	}
	out.nodes = append(out.nodes[:0], a.nodes[:prefixEnd]...)
	for _, r := range routines[pinned:] {
		out.nodes = append(out.nodes, r.body...)
	}
	for _, i := range b.tail {
		out.nodes = append(out.nodes, a.nodes[i])
	}
	for i := range out.nodes {
		out.nodes[i].longBranch = false
		out.nodes[i].pageBranch = false
	}
	return out
}
