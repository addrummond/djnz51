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
	body       []pageStep
	addr, size int
	calls      []pageCall
	indexed    bool
	bins       []uint16
}

// Each endpoint stores its own offset first. Page equality is symmetric,
// so scoring a move needs neither the direction nor a second owner pointer.
type pageCall struct {
	other         *routine
	local, remote int32
}

func (r *routine) connect(other *routine, after, offset int) {
	r.calls = append(r.calls, pageCall{other, int32(after), int32(offset)})
	other.calls = append(other.calls, pageCall{r, int32(offset), int32(after)})
}

// Count endpoints strictly below each offset, including calls whose
// return PC is exactly the end of the body. Dense counts let every
// insertion probe select its crossing edges with two indexed loads.
// Short adjacency lists are cheaper to scan than to sort and index.
func (r *routine) indexCalls() {
	r.indexed = len(r.calls) >= 12 && len(r.calls) <= 65535 && r.size < 2048
	if !r.indexed {
		return
	}
	slices.SortFunc(r.calls, func(a, b pageCall) int { return int(a.local - b.local) })
	bins := resizeScratch(&r.bins, r.size+2)
	k := 0
	for i, c := range r.calls {
		for ; k <= int(c.local); k++ {
			bins[k] = uint16(i)
		}
	}
	for ; k < len(bins); k++ {
		bins[k] = uint16(len(r.calls))
	}
}

func (r *routine) crossing(boundary, distance int) []pageCall {
	if !r.indexed {
		return r.calls
	}
	return r.calls[r.bins[max(0, boundary-distance)]:r.bins[min(boundary, r.size+1)]]
}

// Score only incident edges. Move the left routine first so an edge
// between the two routines sees the updated remote address when its
// second endpoint moves.
func (r *routine) shift(delta int, calls []pageCall) int {
	gain := 0
	for _, c := range calls {
		local := r.addr + int(c.local)
		page := (c.other.addr + int(c.remote)) >> 11
		gain += int(boolValue((local+delta)>>11 == page)) - int(boolValue(local>>11 == page))
	}
	r.addr += delta
	return gain
}

func swapRoutines(left, right *routine) int {
	start, end := left.addr, right.addr+right.size
	l, r := left.calls, right.calls
	if end>>11 == (start>>11)+1 {
		// Both moves span the same interval. Only local offsets in
		// [boundary-distance, boundary) change page on either side.
		boundary := 2048 - (start & 2047)
		l = left.crossing(boundary, right.size)
		r = right.crossing(boundary, left.size)
	}
	gain := left.shift(right.size, l)
	return gain + right.shift(-left.size, r)
}

// Try every insertion point for each routine. Keep the current order
// on ties. A swap moves the two endpoints separately so a call between
// the swapped routines is accounted for exactly once.
func (b *clusterScratch) orderRoutines(order []*routine) bool {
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
	b.sweep = append(b.sweep[:0], order...)
	for pass := 0; pass < 3; pass++ {
		prev := score
		for _, r := range b.sweep {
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
					value += swapRoutines(prev, r)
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
				value += swapRoutines(r, next)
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
// Keep adjacency lists and sweep order with their slots. Clear the
// routine bodies before returning the graph to the pool.
type clusterScratch struct {
	edges []pendingCall
	byID  []*routine
	slots []*routine
	sweep []*routine
	tail  []int
}

var clusterBuffers sync.Pool

func borrowCluster() *clusterScratch {
	if b, _ := clusterBuffers.Get().(*clusterScratch); b != nil {
		return b
	}
	return new(clusterScratch)
}

func (b *clusterScratch) release() {
	b.byID = b.byID[:0]
	for _, r := range b.slots {
		r.body = nil
	}
	clusterBuffers.Put(b)
}

// The compiler emits startup, complete functions, interrupt wrappers,
// tables and leaf helpers. Helpers can also occur between functions.
// Keep startup in place and preserve fallthrough to a nonreturning main.
func (b *clusterScratch) clusterCalls(memo *searchMemo, order pageOrder, halt, tails bool, bias int, out []pageStep) []pageStep {
	steps, labels := order.steps, order.symbols
	label := func(v *pageStep) string { return order.asm.nodes[v.index].label }
	byID := resizeScratch(&b.byID, len(steps)+1)
	clear(byID)
	routines := b.slots[:0]
	prefixEnd := 0
	b.edges = b.edges[:0]
	b.tail = b.tail[:0]

	for i := 0; i < len(steps); {
		n := &steps[i]
		helper := n.kind == labelNode && helperLabel(label(n))
		if n.kind != labelNode || !helper && !n.entry {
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
		*r = routine{addr: begin, calls: r.calls[:0], bins: r.bins}
		byID[n.symbol] = r
		i++
		for i < len(steps) {
			m := &steps[i]
			if m.kind == orgNode {
				return nil
			}
			if helper && m.kind == labelNode {
				table := i+1 < len(steps) && steps[i+1].op == opDB
				if m.entry || helperLabel(label(m)) || strings.HasPrefix(label(m), "@irq.") || table {
					break
				}
			}
			if m.kind == instructionNode && (m.op == opCALL || m.op == opJMP) {
				b.edges = append(b.edges, pendingCall{r, i})
			}
			if tails && m.kind == labelNode && strings.HasPrefix(label(m), "@tail.") {
				byID[m.symbol] = r
			}
			i++
			if !helper && m.kind == labelNode && strings.HasPrefix(label(m), "@end.") && label(m)[len("@end."):] == label(n) {
				break
			}
		}
		r.body = steps[start:i]
		r.size = labels.pcs[i-1] - begin
		if v := &steps[i-1]; v.kind == instructionNode {
			r.size += v.width(v.op, int(v.base))
		}
	}
	// Compute offsets while every routine still has its measured PC.
	// The last node of a helper can be an instruction, so its width
	// was included separately when closing the body above.
	for _, edge := range b.edges {
		r := edge.from
		n := &steps[edge.index]
		k := byID[n.symbol]
		if k != nil && k != r {
			r.connect(k, labels.pcs[edge.index]-r.addr+2, order.target(n)-k.addr)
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
	if !halt && len(routines) > 0 && label(&routines[0].body[0]) == "main" {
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
	changed := b.orderRoutines(routines[pinned:])
	if done != nil {
		done()
	}
	if !changed {
		return nil
	}
	out = append(out[:0], steps[:prefixEnd]...)
	for _, r := range routines[pinned:] {
		out = append(out, r.body...)
	}
	for _, i := range b.tail {
		out = append(out, steps[i])
	}
	for i := range out {
		out[i].branchForm = branchForm{}
	}
	return out
}
