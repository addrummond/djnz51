package mcs51

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"github.com/addrummond/djnz51/internal/ihex"
	"maps"
	"slices"
	"strings"
	"sync"
)

func helperLabel(name string) bool {
	return strings.HasPrefix(name, "@arith.") || strings.HasPrefix(name, "@outline.")
}

// Compare complete images because moving a routine changes branch widths,
// which in turn changes page boundaries. Always keep a working baseline.
func (a *Asm) buildPlaced() (ihex.Image, map[string]int, string, error) { return a.placeWith(nil, 0) }
func (a *Asm) placeWith(memo *searchMemo, limit int) (ihex.Image, map[string]int, string, error) {
	fuseBitBranches(a)
	consumeBits(a)
	tables := a.switchTables()
	img, labels, lst, err := a.buildOrdered(memo, limit)
	if tables != nil {
		defer tables.releaseNodes()
		// The table alternative must be strictly smaller. A refined
		// search can improve an initially tied layout, so keep its gate.
		if err == nil && (memo == nil || memo.refineSize == 0) {
			limit = len(img)
		}
		if small, syms, listing, e := tables.buildOrdered(memo, limit); e == nil && (err != nil || len(small) < len(img)) {
			return small, syms, listing, nil
		}
	}
	return img, labels, lst, err
}

// The same switch choice as placeWith, without materializing either image.
func (a *Asm) measurePages(memo *searchMemo, limit int) (pageCost, error) {
	fuseBitBranches(a)
	consumeBits(a)
	tables := a.switchTables()
	var best pageCost
	_, _, _, err := a.linkOrder(memo, limit, &best)
	if tables != nil {
		defer tables.releaseNodes()
		if err == nil {
			limit = best.size
		}
		var alt pageCost
		if _, _, _, fail := tables.linkOrder(memo, limit, &alt); fail == nil && (err != nil || alt.size < best.size) {
			return alt, nil
		} else if err != nil && fail == errNoGain {
			err = fail
		}
	}
	return best, err
}

// Only two clustered orders are live at once: the winner and the next
// challenger. The two seeds have independent storage because the second
// seed can still lead to a better order even when it loses itself.
type pageBuffer struct {
	owner     *assemblyBuffers
	asm       Asm
	labels    map[string]int
	pcs       []int
	positions []int
	steps     []pageStep
}

var pageBuffers [8]sync.Pool

func borrowPageBuffer(n int) *pageBuffer { return (*assemblyBuffers)(nil).pagesFor(n) }

func (p *assemblyBuffers) pagesFor(n int) *pageBuffer {
	size := n
	var b *pageBuffer
	if k := nodeClass(n); k < len(pageBuffers) {
		if p != nil {
			b = reuseBuffer(p, &p.pages[k])
		} else {
			b, _ = pageBuffers[k].Get().(*pageBuffer)
		}
		n = 512 << k
	}
	if b == nil {
		b = &pageBuffer{owner: p, labels: make(map[string]int, n/3)}
	}
	if cap(b.asm.nodes) < n {
		b.asm.nodes = make([]node, 0, n)
	}
	b.asm.nodes = b.asm.nodes[:0]
	b.positions = b.positions[:0]
	b.pcs = slices.Grow(b.pcs[:0], n)[:size]
	return b
}

func (b *pageBuffer) release() {
	clear(b.asm.nodes)
	clear(b.labels)
	if k := nodeClass(cap(b.asm.nodes)); k < len(pageBuffers) && cap(b.asm.nodes) == 512<<k {
		if b.owner != nil {
			retainBuffer(b.owner, &b.owner.pages[k], b, (nodeBytes+56)*cap(b.asm.nodes)+pageStepBytes*cap(b.steps))
		} else {
			pageBuffers[k].Put(b)
		}
	}
}

func (a *Asm) buildOrdered(memo *searchMemo, limit int) (ihex.Image, map[string]int, string, error) {
	return a.linkOrder(memo, limit, nil)
}

// A survey compares occupied bytes and flash fit. Save the end separately
// because interrupt vectors and explicit origins can leave holes.
type pageCost struct{ size, end int }

func (a *Asm) linkOrder(memo *searchMemo, limit int, cost *pageCost) (ihex.Image, map[string]int, string, error) {
	if memo != nil && memo.stats != nil {
		defer memo.stats.pages.measure()()
	}
	var key digest
	cacheable := false
	cache := memo
	if memo != nil && memo.parent != nil {
		cache = memo.parent
	}
	if cache != nil && cache.seeds != nil && len(a.nodes) > 2048/3 {
		var done func()
		if cache.stats != nil {
			done = cache.stats.layoutKeys.measure()
		}
		key, cacheable = a.layoutKey()
		if done != nil {
			done()
		}
		// A refined order is valid only for the same search budget
		// and size gate. Never use it to score a normal inlining trial.
		ordinary := key
		if memo.refineSize != 0 {
			key = sha256.Sum256(binary.AppendUvarint(append(key[:], boolValue(memo.schedule)), uint64(memo.refineSize)))
		}
		plan, ok := cache.seeds[key]
		current, local := cache.layouts.Load(key)
		if local {
			plan, ok = current.(savedLayout), true
		}
		// When a just-measured ordinary layout misses the size gate,
		// refinement would return that same permutation. Keep the refined
		// key for any fresh search if replay fails validation.
		if cacheable && !ok && memo.refineSize != 0 {
			if v, found := cache.layouts.Load(ordinary); found && v.(savedLayout).Size != memo.refineSize {
				plan, ok, local = v.(savedLayout), true, true
			}
		}
		if cacheable && ok {
			// The checksummed layout records the exact occupied size.
			// Fixed operands may invalidate this candidate, but cannot
			// improve its score. Only prune optional inlining trials.
			if (cost == nil || !memo.survey) && limit > 0 && plan.Size >= limit {
				if cache.stats != nil {
					cache.stats.skipped.Add(1)
					cache.stats.layoutReuse.hit(local)
				}
				cache.saveLayout(plan)
				return nil, nil, "", errNoGain
			}
			if img, syms, lst, ok := plan.replayOrder(a, cost); ok {
				if cache.stats != nil {
					cache.stats.layoutHits.Add(1)
					cache.stats.layoutReuse.hit(local)
				}
				cache.saveLayout(plan)
				if cost != nil && limit > 0 && cost.size >= limit {
					return nil, nil, "", errNoGain
				}
				return img, syms, lst, nil
			}
		}
	}
	// Keep the initial relaxation in the packing buffer until all
	// permutations finish. Only a winning seed publishes its labels.
	var packed *pageBuffer
	if memo != nil && len(a.nodes) > 1024 {
		packed = memo.assemblyPool().pagesFor(len(a.nodes))
		defer packed.release()
	}
	initial, addresses, size, err := a.measureLayout(packed, 0, true)
	labels := initial.names
	if err != nil {
		return nil, nil, "", err
	}
	// Stack selection needs proof that the lower placement links.
	// Only skip permutations after validating its original order.
	if limit > 0 && a.minimumSize() >= limit {
		return nil, nil, "", errNoGain
	}
	if size <= 2048 {
		if limit > 0 && size >= limit {
			return nil, nil, "", errNoGain
		}
		if cost != nil {
			*cost = pageCost{size, initial.end}
			return nil, nil, "", nil
		}
		if packed != nil {
			labels = maps.Clone(labels)
		}
		return a.encode(labels, addresses)
	}
	var seed pageSeed
	if packed != nil {
		a.packPages(&packed.asm)
		seed.full = a
		// The original symbol table uses names. Reuse the position
		// storage for the corresponding PCs of its packed nodes.
		initial.pcs = resizeScratch(&packed.positions, len(packed.asm.nodes))
		for i := range packed.asm.nodes {
			initial.pcs[i] = addresses[packed.asm.nodes[i].ordinal]
		}
		a = &packed.asm
	}
	seed.original = pageOrder{asm: a, symbols: initial, pcs: addresses, size: size}
	numbered := packed != nil && len(a.nodes) <= 65535
	if packed != nil {
		seed.original.prepare(&packed.steps, numbered)
	} else {
		seed.original.prepare(&seed.original.steps, false)
	}
	// Bias affects only clustering. Place and relax the helper order
	// once, then keep its instructions and symbol positions read-only
	// until every search has finished. A larger seed may still win
	// after clustering, so measure it without a size bound.
	near := memo.assemblyPool().pagesFor(len(a.nodes))
	defer near.release()
	if alt := a.nearbyHelpers(initial, &near.asm); alt != nil {
		seed.near = seed.measure(alt, near, 0)
		if seed.near.asm != nil {
			seed.near.prepare(&near.steps, len(seed.near.symbols.positions) > 0)
		}
	}
	var save *savedLayout
	if cacheable {
		save = &savedLayout{Key: key}
		defer func() {
			if save.Size > 0 {
				cache.saveLayout(*save)
			}
		}()
	}
	img, syms, lst, err := seed.searchOrder(memo, limit, 0, save, cost)
	if cost != nil || err != nil || memo == nil || memo.refineSize != len(img) {
		return img, syms, lst, err
	}

	// Each long call can shift later routines by one byte. Explore
	// small errors in both directions, allowing each search to take
	// several steps before comparing it with the incumbent. The bias
	// affects scoring only. Every layout uses the real origin and PCs.
	radius := 8
	if memo.schedule {
		// New helpers can change the assignment of entire groups of
		// routines. Only the last size trial gets the wider search.
		radius = 64
	}
	// A lower bias wins ties. Let an earlier trial match a later
	// incumbent even when it starts after that incumbent finishes.
	var mu sync.Mutex
	winner := -radius - 1
	memo.parallel(2*radius, searchParallelism(len(a.nodes)/3), func(i int) {
		bias := i - radius
		if bias >= 0 {
			bias++
		}
		mu.Lock()
		bound := len(img)
		if bias < winner {
			bound++
		}
		mu.Unlock()
		var candidate *savedLayout
		if cacheable {
			candidate = &savedLayout{Key: key}
		}
		small, other, listing, e := seed.searchOrder(memo, bound, bias, candidate, nil)
		if e != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if len(small) < len(img) || len(small) == len(img) && bias < winner {
			img, syms, lst, winner = small, other, listing, bias
			if cacheable {
				*save = *candidate
			}
		}
	})
	return img, syms, lst, nil
}

// Both relaxed orders are shared by all independent searches.
type pageSeed struct {
	full           *Asm
	original, near pageOrder
}

type pageOrder struct {
	steps   []pageStep
	asm     *Asm
	symbols pageSymbols
	pcs     []int
	size    int
}

func (s *pageSeed) measure(alt *Asm, buf *pageBuffer, bound int) pageOrder {
	count := len(s.original.asm.nodes)
	if s.full != nil && count <= 65535 && len(alt.nodes) == count {
		resizeScratch(&buf.positions, count+1)
	} else {
		buf.positions = buf.positions[:0]
	}
	syms, pcs, size, err := alt.measureOrder(buf, bound)
	if err != nil {
		return pageOrder{}
	}
	return pageOrder{asm: alt, symbols: syms, pcs: pcs, size: size}
}

// Packed trials refer to the validated seed's symbols by number. Their
// PC and position slices belong to the same page buffer and move together.
// The uncompressed seed and the final image use ordinary symbol names.
type pageSymbols struct {
	end            int
	names          map[string]int
	positions, pcs []int
}

func (s pageSymbols) address(n *node) int {
	if len(s.positions) > 0 {
		return s.pcs[s.positions[n.symbol]]
	}
	return s.names[n.label]
}

func (seed *pageSeed) searchOrder(memo *searchMemo, limit, bias int, save *savedLayout, cost *pageCost) (ihex.Image, map[string]int, string, error) {
	best := seed.original
	_, halt := best.symbols.names["@halt"]
	retries := 0
	buffers := memo.assemblyPool()
	scratch := buffers.borrowOrder(len(best.steps))
	other := buffers.borrowOrder(len(best.steps))
	defer scratch.release()
	defer other.release()
	graph := borrowCluster()
	defer graph.release()
	try := func(src *Asm, alt []pageStep) bool {
		trial := scratch.measure(src, alt, best.size)
		if trial.asm == nil || trial.size >= best.size {
			return false
		}
		best = trial
		retries = 0
		scratch, other = other, scratch
		return true
	}
	// Clustering can make a more expensive starting order win after
	// relaxation. Explore both seeds independently.
	// If both final probes failed, repeating them on the very same
	// incumbent after the next seed fails cannot change the result.
	settled := false
	for _, order := range [...]pageOrder{seed.original, seed.near} {
		if order.asm == nil {
			continue
		}
		if order.size < best.size {
			best, retries, settled = order, 0, false
		}
		for pass := 0; pass < 2; pass++ {
			if !try(order.asm, graph.clusterCalls(memo, order, halt, false, bias, scratch.steps)) {
				break
			}
			settled = false
			order = best
		}
		if settled {
			continue
		}
		settled = !try(best.asm, graph.clusterCalls(memo, best, halt, true, bias, scratch.steps))
		next := retries + 1
		if try(best.asm, best.retry(scratch.steps)) {
			retries, settled = next, false
		}
	}
	if save != nil && (bias == 0 || best.size < limit) {
		*save = saveLayout(save.Key, best, retries, best.size)
	}
	if limit > 0 && best.size >= limit {
		return nil, nil, "", errNoGain
	}
	if cost != nil {
		*cost = pageCost{best.size, best.symbols.end}
		return nil, nil, "", nil
	}
	if &best.steps[0] == &seed.original.steps[0] {
		if seed.full != nil {
			return seed.full.encode(maps.Clone(best.symbols.names), best.pcs)
		}
		return best.asm.encode(best.symbols.names, best.pcs)
	}
	count := len(best.steps)
	if seed.full != nil {
		count = len(seed.full.nodes)
	}
	expanded := Asm{owner: buffers, nodes: buffers.nodesFor(count)}
	defer expanded.releaseNodes()
	for i := range best.steps {
		v := &best.steps[i]
		n := best.asm.nodes[v.index]
		n.branchForm = v.branchForm
		if seed.full == nil {
			expanded.nodes = append(expanded.nodes, n)
		} else {
			expanded.expandStep(seed.full, n)
		}
	}
	// Reordering preserves the full set of labels, including packed markers.
	return expanded.buildSized(0, len(seed.original.symbols.names))
}

// Validate every order before it can seed another search. Only the winner
// needs an image map and a formatted listing.
func (a *Asm) measureOrder(buf *pageBuffer, limit int) (pageSymbols, []int, int, error) {
	return a.measureLayout(buf, limit, buf == nil)
}

func (a *Asm) measureLayout(buf *pageBuffer, limit int, validateAll bool) (pageSymbols, []int, int, error) {
	var labels map[string]int
	var pcs []int
	var err error
	plan := relaxPlans.Get().(*relaxPlan)
	defer relaxPlans.Put(plan)
	if buf == nil {
		labels, pcs, err = a.relaxWith(plan, 0)
	} else {
		if len(buf.positions) > 0 {
			plan.positions = buf.positions
		}
		labels, pcs, err = a.relaxInto(buf.labels, buf.pcs, limit, plan)
		plan.positions = nil
	}
	if err != nil {
		return pageSymbols{}, nil, 0, err
	}
	var end int
	var unordered bool
	size := 0
	for i, width := range plan.widths {
		if a.nodes[i].kind != instructionNode {
			continue
		}
		n := &a.nodes[i]
		// Clustered orders only move validated nodes. Fixed operands and
		// their widths are independent of the new PC.
		if validateAll || n.label != "" {
			var scratch instructionBuffer
			var data []byte
			if buf != nil && len(buf.positions) > 0 {
				data, err = scratch.encodeTarget(*n, pcs[i], pcs[buf.positions[n.symbol]], true)
			} else {
				data, err = scratch.encode(*n, pcs[i], labels)
			}
			if err != nil {
				return pageSymbols{}, nil, 0, err
			}
			if len(data) != width {
				return pageSymbols{}, nil, 0, fmt.Errorf("line %d: inconsistent size for %s", n.line, n.op)
			}
		}
		if width > 0 {
			unordered = unordered || pcs[i] < end
			end = max(end, pcs[i]+width)
		}
		size += width
	}
	if unordered {
		if err := a.checkOverlap(pcs, plan.widths); err != nil {
			return pageSymbols{}, nil, 0, err
		}
	}
	if buf != nil && len(buf.positions) > 0 {
		return pageSymbols{end: end, positions: buf.positions, pcs: pcs}, pcs, size, nil
	}
	return pageSymbols{end: end, names: labels, pcs: pcs}, pcs, size, nil
}

// Initial branch expansion can make a long call local again. Retry
// just those transfers and let Build recheck the new layout.
func (a *Asm) retryLocal(labels pageSymbols, dst *Asm) *Asm {
	var alt *Asm
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.longBranch && (n.op == opCALL || n.op == opJMP) && (labels.pcs[i]+2)>>11 == labels.address(n)>>11 {
			if alt == nil {
				alt = dst
				alt.nodes = append(alt.nodes[:0], a.nodes...)
			}
			alt.nodes[i].longBranch = false
		}
	}
	return alt
}

// Leaf helpers are appended after all tables. Try moving each to a
// function boundary on the page with the most calls to it.
func (a *Asm) nearbyHelpers(labels pageSymbols, alt *Asm) *Asm {
	// Only the first gap on a page can win. Use one-based indices
	// since a returning main may leave a gap before the first node.
	// A return PC can be exactly one past the end of code space.
	var gaps [33]int
	var starts []int
	calls := map[string][]byte{}
	_, halt := labels.names["@halt"]
	for i := range a.nodes {
		n := &a.nodes[i]
		switch n.kind {
		case labelNode:
			page := labels.pcs[i] >> 11
			if helperLabel(n.label) {
				starts = append(starts, i)
			}
			if gaps[page] == 0 {
				if strings.HasPrefix(n.label, "@end.") {
					gaps[page] = i + 2
				} else if halt && n.label == "main" {
					gaps[page] = i + 1
				}
			}
		case instructionNode:
			if n.op == opCALL && helperLabel(n.label) {
				calls[n.label] = append(calls[n.label], byte((labels.pcs[i]+2)>>11))
			}
		}
	}
	if len(starts) == 0 || gaps == [33]int{} {
		return nil
	}
	insert := map[int][][2]int{}
	var points []int
	cut := starts[0]
	starts = append(starts, len(a.nodes))
	for j, idx := range starts[:len(starts)-1] {
		var hits [33]int
		best, score := cut, 0
		for _, page := range calls[a.nodes[idx].label] {
			at := gaps[page] - 1
			if at < 0 {
				continue
			}
			hits[page]++
			if hits[page] > score || hits[page] == score && at < best {
				best, score = at, hits[page]
			}
		}
		if best <= cut {
			if insert[best] == nil {
				points = append(points, best)
			}
			insert[best] = append(insert[best], [2]int{idx, starts[j+1]})
		}
	}
	// The number of distinct insertion points is bounded by the page
	// count plus the original helper position.
	slices.Sort(points)
	alt.nodes = alt.nodes[:0]
	start := 0
	for _, i := range points {
		alt.nodes = append(alt.nodes, a.nodes[start:i]...)
		for _, span := range insert[i] {
			alt.nodes = append(alt.nodes, a.nodes[span[0]:span[1]]...)
		}
		start = i
	}
	alt.nodes = append(alt.nodes, a.nodes[start:cut]...)
	for i := range alt.nodes {
		alt.nodes[i].longBranch = false
		alt.nodes[i].pageBranch = false
	}
	return alt
}

func (m *searchMemo) saveLayout(plan savedLayout) {
	if _, ok := m.layouts.Load(plan.Key); !ok && m.layoutBudget.admit(&m.layouts, int64(224+len(plan.Runs)), 48<<20) {
		m.layouts.Store(plan.Key, plan)
	}
}

func (c pageCost) output() Output {
	return c.onTarget(Map{})
}

// From the last vector or trial origin to the end, every address is
// occupied. A reservation in that interval acts as a lower flash limit.
func (m Map) flashCeiling() int {
	flash := m.Device().FlashBytes
	limit := flash
	for _, r := range m.FixedCode {
		if r.Address+r.Size > flash {
			return -1
		}
		limit = min(limit, r.Address)
	}
	return limit
}

func (c pageCost) onTarget(m Map) Output {
	return Output{probe: &probe{size: c.size, overflow: c.end > m.flashCeiling()}}
}

// Relaxation checks the 16-bit address limit. Only a backward origin
// can revisit an occupied byte.
func (a *Asm) checkOverlap(pcs, widths []int) error {
	var used [1024]uint64
	for i, w := range widths {
		for j := range w {
			at := pcs[i] + j
			mask := uint64(1) << (at % 64)
			if used[at/64]&mask != 0 {
				return fmt.Errorf("line %d: instruction overlaps address 0x%04X", a.nodes[i].line, at)
			}
			used[at/64] |= mask
		}
	}
	return nil
}

// Page ordering preserves instructions. Count only the shortest
// encoding of each transfer, excluding holes between origins.
func (a *Asm) minimumSize() int {
	total := 0
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.kind != instructionNode {
			continue
		}
		total += n.shortWidth()
	}
	return total
}
