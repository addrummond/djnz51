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
		if small, syms, listing, e := tables.buildOrdered(memo, limit); e == nil && (err != nil || len(small) < len(img)) {
			return small, syms, listing, nil
		}
	}
	return img, labels, lst, err
}

// Only two clustered orders are live at once: the winner and the next
// challenger. The two seeds have independent storage because the second
// seed can still lead to a better order even when it loses itself.
type pageBuffer struct {
	asm       Asm
	labels    map[string]int
	pcs       []int
	positions []int
}

var pageBuffers sync.Pool

func borrowPageBuffer(n int) *pageBuffer {
	b, _ := pageBuffers.Get().(*pageBuffer)
	if b == nil {
		b = &pageBuffer{labels: make(map[string]int, n/3)}
	}
	b.asm.nodes = slices.Grow(b.asm.nodes[:0], n)
	b.positions = b.positions[:0]
	b.pcs = slices.Grow(b.pcs[:0], n)[:n]
	return b
}

func (b *pageBuffer) release() {
	clear(b.asm.nodes)
	clear(b.labels)
	pageBuffers.Put(b)
}

func (a *Asm) buildOrdered(memo *searchMemo, limit int) (ihex.Image, map[string]int, string, error) {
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
		key, cacheable = a.layoutKey()
		// A refined order is valid only for the same search budget
		// and size gate. Never use it to score a normal inlining trial.
		if memo.refineSize != 0 {
			key = sha256.Sum256(binary.AppendUvarint(append(key[:], boolValue(memo.schedule)), uint64(memo.refineSize)))
		}
		plan, ok := cache.seeds[key]
		if current, hit := cache.layouts.Load(key); hit {
			plan, ok = current.(savedLayout), true
		}
		if cacheable && ok {
			// The checksummed layout records the exact occupied size.
			// Fixed operands may invalidate this candidate, but cannot
			// improve its score. Only prune optional inlining trials.
			if limit > 0 && plan.Size >= limit {
				if cache.stats != nil {
					cache.stats.skipped.Add(1)
				}
				cache.saveLayout(plan)
				return nil, nil, "", errNoGain
			}
			if img, syms, lst, ok := plan.replay(a); ok {
				if cache.stats != nil {
					cache.stats.layoutHits.Add(1)
				}
				cache.saveLayout(plan)
				return img, syms, lst, nil
			}
		}
	}
	// Keep the initial relaxation in the packing buffer until all
	// permutations finish. Only a winning seed publishes its labels.
	var packed *pageBuffer
	if memo != nil && len(a.nodes) > 1024 {
		packed = borrowPageBuffer(len(a.nodes))
		defer packed.release()
	}
	initial, addresses, size, err := a.measureLayout(packed, 0, true)
	labels := initial.names
	if err != nil {
		return nil, nil, "", err
	}
	if size <= 2048 {
		if limit > 0 && size >= limit {
			return nil, nil, "", errNoGain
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
		a = &packed.asm
	}
	seed.original = pageOrder{a, initial, addresses, size}
	// Bias affects only clustering. Place and relax the helper order
	// once, then keep its instructions and symbol positions read-only
	// until every search has finished. A larger seed may still win
	// after clustering, so measure it without a size bound.
	near := borrowPageBuffer(len(a.nodes))
	defer near.release()
	if alt := a.nearbyHelpers(labels, &near.asm); alt != nil {
		seed.near = seed.measure(alt, near, 0)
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
	img, syms, lst, err := seed.searchOrder(memo, limit, 0, save)
	if err != nil || memo == nil || memo.refineSize != len(img) {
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
		small, other, listing, e := seed.searchOrder(memo, bound, bias, candidate)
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
	return pageOrder{alt, syms, pcs, size}
}

// Packed trials refer to the validated seed's symbols by number. Their
// PC and position slices belong to the same page buffer and move together.
// The uncompressed seed and the final image use ordinary symbol names.
type pageSymbols struct {
	names          map[string]int
	positions, pcs []int
}

func (s pageSymbols) address(n *node) int {
	if len(s.positions) > 0 {
		return s.pcs[s.positions[n.symbol]]
	}
	return s.names[n.label]
}

func (seed *pageSeed) searchOrder(memo *searchMemo, limit, bias int, save *savedLayout) (ihex.Image, map[string]int, string, error) {
	best := seed.original
	_, halt := best.symbols.names["@halt"]
	retries := 0
	scratch := borrowPageBuffer(len(best.asm.nodes))
	other := borrowPageBuffer(len(best.asm.nodes))
	defer scratch.release()
	defer other.release()
	graph := borrowCluster()
	defer graph.release()
	try := func(alt *Asm) bool {
		if alt == nil {
			return false
		}
		trial := seed.measure(alt, scratch, best.size)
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
	for _, order := range [...]pageOrder{seed.original, seed.near} {
		if order.asm == nil {
			continue
		}
		if order.size < best.size {
			best, retries = order, 0
		}
		for pass := 0; pass < 2; pass++ {
			if !try(graph.clusterCalls(memo, order.asm, order.symbols, halt, false, bias, &scratch.asm)) {
				break
			}
			order = best
		}
		try(graph.clusterCalls(memo, best.asm, best.symbols, halt, true, bias, &scratch.asm))
		next := retries + 1
		if try(best.asm.retryLocal(best.symbols, &scratch.asm)) {
			retries = next
		}
	}
	if save != nil && (bias == 0 || best.size < limit) {
		*save = saveLayout(save.Key, best.asm, retries, best.size)
	}
	if limit > 0 && best.size >= limit {
		return nil, nil, "", errNoGain
	}
	if seed.full != nil {
		if best.asm == seed.original.asm {
			return seed.full.encode(maps.Clone(best.symbols.names), best.pcs)
		}
		expanded := borrowPageBuffer(len(seed.full.nodes))
		defer expanded.release()
		best.asm.expandPages(seed.full, &expanded.asm)
		return expanded.asm.Build()
	}
	if best.asm != seed.original.asm {
		best.symbols.names = maps.Clone(best.symbols.names)
	}
	return best.asm.encode(best.symbols.names, best.pcs)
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
		labels, pcs, err = a.relaxWith(plan)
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
	var used [1024]uint64
	size := 0
	for i, width := range plan.widths {
		if a.nodes[i].kind != instructionNode {
			continue
		}
		n := &a.nodes[i]
		// Clustered orders only move validated nodes. Fixed operands and
		// their widths are independent of the new PC.
		if validateAll || n.label != "" {
			var data []byte
			if buf != nil && len(buf.positions) > 0 {
				data, err = encodeTarget(*n, pcs[i], pcs[buf.positions[n.symbol]], true)
			} else {
				data, err = encodeInstruction(*n, pcs[i], labels)
			}
			if err != nil {
				return pageSymbols{}, nil, 0, err
			}
			if len(data) != width {
				return pageSymbols{}, nil, 0, fmt.Errorf("line %d: inconsistent size for %s", n.line, n.op)
			}
		}
		for j := range width {
			at := pcs[i] + j
			if at > 0xffff {
				return pageSymbols{}, nil, 0, fmt.Errorf("line %d: instruction exceeds 8051 code space", n.line)
			}
			mask := uint64(1) << (at % 64)
			if used[at/64]&mask != 0 {
				return pageSymbols{}, nil, 0, fmt.Errorf("line %d: instruction overlaps address 0x%04X", n.line, at)
			}
			used[at/64] |= mask
		}
		size += width
	}
	if buf != nil && len(buf.positions) > 0 {
		return pageSymbols{positions: buf.positions, pcs: pcs}, pcs, size, nil
	}
	return pageSymbols{names: labels}, pcs, size, nil
}

// Initial branch expansion can make a long call local again. Retry
// just those transfers and let Build recheck the new layout.
func (a *Asm) retryLocal(labels pageSymbols, dst *Asm) *Asm {
	var alt *Asm
	pc := 0
	for i, n := range a.nodes {
		switch n.kind {
		case orgNode:
			pc = n.org
		case instructionNode:
			if n.longBranch && (n.op == opCALL || n.op == opJMP) && (pc+2)>>11 == labels.address(&n)>>11 {
				if alt == nil {
					alt = dst
					alt.nodes = append(alt.nodes[:0], a.nodes...)
				}
				alt.nodes[i].longBranch = false
			}
			pc += instrSize(n)
		}
	}
	return alt
}

// Leaf helpers are appended after all tables. Try moving each to a
// function boundary on the page with the most calls to it.
func (a *Asm) nearbyHelpers(labels map[string]int, alt *Asm) *Asm {
	type boundary struct{ index, page int }
	var starts []int
	var gaps []boundary
	calls := map[string][]int{}
	pc := 0
	for i, n := range a.nodes {
		switch n.kind {
		case orgNode:
			pc = n.org
		case labelNode:
			if helperLabel(n.label) {
				starts = append(starts, i)
			}
			if strings.HasPrefix(n.label, "@end.") {
				gaps = append(gaps, boundary{i + 1, pc >> 11})
			}
			if n.label == "main" {
				if _, ok := labels["@halt"]; ok {
					gaps = append(gaps, boundary{i, pc >> 11})
				}
			}
		case instructionNode:
			if n.op == opCALL && helperLabel(n.label) {
				calls[n.label] = append(calls[n.label], pc+2)
			}
			pc += instrSize(n)
		}
	}
	if len(starts) == 0 || len(gaps) == 0 {
		return nil
	}
	insert := map[int][][2]int{}
	cut := starts[0]
	starts = append(starts, len(a.nodes))
	for j, idx := range starts[:len(starts)-1] {
		name := a.nodes[idx].label
		best, score := cut, 0
		sites := calls[name]
		for _, gap := range gaps {
			hits := 0
			for _, from := range sites {
				if from>>11 == gap.page {
					hits++
				}
			}
			if hits > score {
				best, score = gap.index, hits
			}
		}
		insert[best] = append(insert[best], [2]int{idx, starts[j+1]})
	}
	alt.nodes = alt.nodes[:0]
	for i := 0; i <= cut; i++ {
		for _, span := range insert[i] {
			alt.nodes = append(alt.nodes, a.nodes[span[0]:span[1]]...)
		}
		if i < cut {
			alt.nodes = append(alt.nodes, a.nodes[i])
		}
	}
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
