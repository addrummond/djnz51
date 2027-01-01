package mcs51

import (
	"bytes"
	"fmt"
	"github.com/addrummond/djnz51/internal/ihex"
	"hash/maphash"
	"math/bits"
	"slices"
	"strconv"
	"strings"
)

type outlineCandidate struct {
	sites                  []int
	start                  int
	next                   uint32
	count, bytes, callSize int
	tail                   bool
}

// Charge the selected call estimate. A terminal call in the original run
// could encode as a two-byte ACALL. Its replacement in the helper is
// a jump of at most three bytes, and takes the place of RET.
func (c *outlineCandidate) saving() int {
	if c.tail {
		return len(c.sites)*(c.bytes-c.callSize-1) - c.bytes
	}
	return len(c.sites)*(c.bytes-c.callSize) - (c.bytes + 1)
}

// No fall-through sequence can contain a second entry point, relocation,
// timing NOP or stack operation. Conservatively reject any operand equal
// to SP's direct address, even an immediate with the same value.
func outlineBytes(n node) []byte {
	var buf instructionBuffer
	return buf.outlineBytes(n)
}

func (buf *instructionBuffer) outlineBytes(n node) []byte {
	if n.kind != instructionNode || n.label != "" || slices.Contains(n.args, 0x81) {
		return nil
	}
	switch n.op {
	case opINLINE, opRET, opRETI, opPUSH, opPOP, opNOP, opDB, opCJNE:
		return nil
	}
	b, err := buf.encodeTarget(n, 0, 0, false)
	if err != nil {
		return nil
	}
	return b
}

// Only search functions with room for one more return address. A later
// pass can share a prefix ending at an earlier helper call. It jumps to
// that helper using the same return address, so stack depth stays bounded.
func outline(a *Asm, eligible map[string]bool) {
	(*searchMemo)(nil).outlineCalls(a, eligible, 3, false)
}

const outlinePasses = 3

func (memo *searchMemo) outlineCalls(a *Asm, eligible map[string]bool, callSize int, nested bool) {
	if memo != nil && memo.skipOutline {
		return
	}
	if memo != nil && memo.stats != nil {
		defer memo.stats.outline.measure()()
	}
	// Hold one buffer through all passes and return it to this build.
	// The number of parallel candidates bounds the amount retained.
	var buffers chan *outlineScratch
	if memo != nil {
		buffers = memo.outlines
	}
	var scratch *outlineScratch
	select {
	case scratch = <-buffers:
	default:
		scratch = new(outlineScratch)
	}
	defer func() {
		select {
		case buffers <- scratch:
		default:
		}
	}()
	scratch.run(a, eligible, outlinePasses, callSize, nested)
}

func (scratch *outlineScratch) run(a *Asm, eligible map[string]bool, passes, callSize int, nested bool) bool {
	defer scratch.release()
	for pass := range passes {
		if !scratch.outlinePass(a, eligible, pass, callSize, nested) {
			return pass > 0
		}
	}
	return true
}

// The compact stream omits source-only labels. Keep their positions in
// the original stream so we can restore them without copying each marker.
type outlineScratch struct {
	groups           []uint32
	candidates       []outlineCandidate
	nodes            []node
	positions        []int
	stream           []byte
	lengths          []int
	left, right, pcs []int

	sources    sourceSet
	prefixes   outlineIndex
	symbols    map[string]int
	entries    []outlineSymbol
	helpers    []node
	profitable []outlineRank
	used       []bool
	starts     []outlineReplacement
}

// A single binding records the incoming transfers and the one-based
// position in the compact stream. Calls always make a label a barrier.
type outlineSymbol struct {
	position     int
	target, call bool
}

// Rank before removing overlaps. Keep comparisons independent of the
// candidate and its variable-length site list.
type outlineRank struct {
	priority, site, index int
}

type outlineReplacement struct{ count, helper int }

var outlineSeed = maphash.MakeSeed()

func resizeScratch[T any](buf *[]T, n int) []T {
	*buf = slices.Grow((*buf)[:0], n)[:n]
	return *buf
}

func (b *outlineScratch) release() {
	clear(b.symbols)
	b.resetPass()
}

func (b *outlineScratch) resetPass() {
	b.nodes = nil
	clear(b.groups)
	clear(b.prefixes.short[:])
	clear(b.prefixes.long)
	clear(b.helpers)
}

// Bucket chains use one-based indices so growing candidates cannot
// invalidate them. Compare the complete encoding and final call target
// on every hit. Only insertion order determines the order of candidates.
func (b *outlineScratch) record(data []byte, start, size, site, count, callSize int) {
	body := data[start : start+size]
	key := (int(maphash.Bytes(outlineSeed, body)) ^ count) & (len(b.groups) - 1)
	end := &b.nodes[b.positions[site+count-1]]
	tail := end.op == opLCALL
	for link := b.groups[key]; link != 0; {
		c := &b.candidates[link-1]
		link = c.next
		if c.count != count || c.bytes != size || c.tail != tail || !bytes.Equal(data[c.start:c.start+size], body) {
			continue
		}
		if tail && b.nodes[b.positions[c.sites[0]+count-1]].label != end.label {
			continue
		}
		if c.sites[len(c.sites)-1]+count <= site {
			c.sites = append(c.sites, site)
		}
		return
	}
	index := len(b.candidates)
	if index == cap(b.candidates) {
		b.candidates = append(b.candidates, outlineCandidate{})
	} else {
		b.candidates = b.candidates[:index+1]
	}
	c := &b.candidates[index]
	*c = outlineCandidate{sites: append(c.sites[:0], site), start: start, next: b.groups[key],
		callSize: callSize, count: count, bytes: size, tail: tail,
	}
	b.groups[key] = uint32(index + 1)
}

// Source positions are transparent to matching only when no transfer
// enters at the marker. Keep every other label as a scheduling barrier.
func sourceMarker(label string, targets, eligible map[string]bool) bool {
	return !targets[label] && eligibleMarker(label, eligible)
}

func eligibleMarker(label string, eligible map[string]bool) bool {
	j := strings.LastIndexByte(label, '.')
	if j < 0 || !eligible[label[:j]] {
		return false
	}
	_, err := strconv.Atoi(label[j+1:])
	return err == nil
}

// Branches keep their IDs as helpers replace instruction runs. Only
// new calls and renamed local edges introduce new names between passes.
func (scratch *outlineScratch) bind(name string) uint32 {
	id := scratch.symbols[name]
	if id == 0 {
		id = len(scratch.entries)
		scratch.symbols[name] = id
		scratch.entries = append(scratch.entries, outlineSymbol{})
	}
	return uint32(id)
}

// Index the input without cloning its instructions. Compute the same
// unrelaxed PCs as layoutInto, omitting only transparent labels. The
// assembler will diagnose malformed input if this optional pass fails.
func (scratch *outlineScratch) index(a *Asm, eligible map[string]bool, first bool) bool {
	// Consecutive IR instructions have numeric PC labels. An untargeted
	// PC is a source marker only. Attach these markers to the shared call
	// at their own site, as for a fused instruction selection.
	if scratch.symbols == nil {
		scratch.symbols = make(map[string]int)
	}

	if first {
		scratch.entries = append(scratch.entries[:0], outlineSymbol{})
	} else {
		clear(scratch.entries)
	}
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.kind == instructionNode && n.label != "" {
			if first {
				n.ordinal = scratch.bind(n.label)
			}
			x := &scratch.entries[n.ordinal]
			x.target = true
			x.call = x.call || n.op == opLCALL
		}
	}
	scratch.nodes = a.nodes
	pos := slices.Grow(scratch.positions[:0], len(a.nodes))
	pcs := resizeScratch(&scratch.pcs, len(a.nodes))
	pc := 0
	for i := range a.nodes {
		n := &a.nodes[i]
		switch n.kind {
		case labelNode:
			if first {
				id := scratch.symbols[n.label]
				if id == 0 && eligibleMarker(n.label, eligible) {
					// New helper references use reserved names. An untargeted
					// source marker stays transparent in subsequent passes.
					n.ordinal = 0
					continue
				}
				if id == 0 {
					n.ordinal = scratch.bind(n.label)
				} else {
					n.ordinal = uint32(id)
				}
			} else if n.ordinal == 0 {
				continue
			}
			x := &scratch.entries[n.ordinal]
			if !first && !x.target && eligibleMarker(n.label, eligible) {
				continue
			}
			if x.position != 0 || n.label == "" || pc > 0xffff {
				return false
			}
			x.position = len(pos) + 1
		case orgNode:
			if n.org < 0 || n.org > 0xffff {
				return false
			}
			pc = n.org
		}
		pcs[len(pos)] = pc
		pos = append(pos, i)
		if n.kind == instructionNode {
			size := n.width()
			pc += size
			if pc > 0x10000 || size == 0 && n.inline() == nil {
				return false
			}
		}
	}
	scratch.positions = pos
	return true
}

func (scratch *outlineScratch) outlinePass(a *Asm, eligible map[string]bool, pass, callSize int, nested bool) bool {
	if len(eligible) == 0 {
		return false
	}
	if pass > 0 {
		scratch.resetPass()
	}
	if !scratch.index(a, eligible, pass == 0) {
		return false
	}
	pos, pcs := scratch.positions, scratch.pcs
	entries := scratch.entries
	// Every branch and its target must move together, including edges
	// from ineligible routines. A call target cannot move at all.
	left, right := resizeScratch(&scratch.left, len(pos)), resizeScratch(&scratch.right, len(pos))
	for i := range pos {
		left[i], right[i] = i, i
	}
	for i := range pos {
		n := &a.nodes[pos[i]]
		if n.kind == instructionNode && n.label != "" && n.op != opLCALL {
			dest := entries[n.ordinal].position - 1
			if dest < 0 {
				return false
			}
			left[i], right[i] = min(i, dest), max(i, dest)
			left[dest], right[dest] = min(i, left[dest]), max(i, right[dest])
		}
	}

	// Each candidate is a slice of a single byte stream. A negative
	// length stops matching, while a local branch label occupies zero bytes.
	lengths := resizeScratch(&scratch.lengths, len(pos))
	data := slices.Grow(scratch.stream[:0], len(pos)*2)
	end := ""
	for i := range pos {
		n := &a.nodes[pos[i]]
		if n.op == opCJNE && n.label == "" {
			// An explicit displacement could cross any replacement.
			return false
		}
		if n.kind == labelNode {
			if eligible[n.label] {
				end = "@end." + n.label
			} else if n.label == end {
				end = ""
			}
		}
		// Preserve distinct trap addresses for source-level diagnostics.
		var buf instructionBuffer
		var encoded []byte
		if end != "" && n.trap() == "" && !n.localCode {
			switch n.op {
			case opLCALL, opJC, opJNC, opJZ, opJNZ, opDJNZR0, opDJNZ, opCJNEA, opCJNER, opJMP, opSJMP, opCJNE:
				dest := 0
				if n.label != "" {
					dest = entries[n.ordinal].position
				}
				if dest > 0 {
					encoded, _ = buf.encodeTarget(*n, pcs[i], pcs[dest-1], true)
				} else {
					encoded, _ = buf.encodeTarget(*n, pcs[i], pcs[0], false)
				}
			default:
				if n.kind == labelNode {
					x := entries[n.ordinal]
					if x.target && !x.call && !eligible[n.label] {
						encoded = []byte{}
					}
				} else {
					encoded = buf.outlineBytes(*n)
				}
			}
		}
		lengths[i] = -1
		if encoded != nil {
			lengths[i] = len(encoded)
			data = append(data, encoded...)
		}
	}
	scratch.stream = data
	// Index only complete instructions. Bound the search at each start
	// to keep the number of candidate strings linear in image size.
	scratch.prefixes.build(data, lengths)
	offset := 0
	// Allow several candidate lengths per starting instruction. Grow
	// with the stream so bucket chains stay short even for large images.
	resizeScratch(&scratch.groups, 1<<bits.Len(uint(len(pos)*4)))
	scratch.candidates = scratch.candidates[:0]
	for i, length := range lengths {
		if length < 0 {
			continue
		}
		start := offset
		offset += length
		if start+4 > len(data) {
			continue
		}
		minSize := scratch.prefixes.minimum(data[start:], callSize)
		if minSize > outlineLimit {
			continue
		}
		maxSize := scratch.prefixes.limit(data, start)
		if maxSize < minSize {
			continue
		}
		size, required := 0, i
		for j := i; j < len(lengths); j++ {
			if !nested && j > i && a.nodes[pos[j-1]].op == opLCALL {
				break
			}
			b := lengths[j]
			if b < 0 || left[j] < i || size+b > maxSize {
				break
			}
			size += b
			required = max(required, right[j])
			if size < minSize || j < required {
				continue
			}
			scratch.record(data, start, size, i, j-i+1, callSize)
		}
	}
	candidates := scratch.profitable[:0]
	for i := range scratch.candidates {
		c := &scratch.candidates[i]
		if saving := c.saving(); saving > 0 {
			candidates = append(candidates, outlineRank{saving*(outlineLimit+1) + c.bytes, c.sites[0], i})
		}
	}
	scratch.profitable = candidates
	slices.SortFunc(candidates, func(x, y outlineRank) int {
		if x.priority != y.priority {
			return y.priority - x.priority
		}
		return x.site - y.site
	})

	// Earlier choices can consume some sites of a later candidate.
	// Require a strict net saving on its remaining disjoint sites.
	used := resizeScratch(&scratch.used, len(pos))
	clear(used)
	starts := resizeScratch(&scratch.starts, len(pos))
	clear(starts)
	helpers := Asm{nodes: scratch.helpers[:0]}
	for _, rank := range candidates {
		c := &scratch.candidates[rank.index]
		c.sites = slices.DeleteFunc(c.sites, func(i int) bool { return slices.Contains(used[i:i+c.count], true) })
		if c.saving() <= 0 {
			continue
		}
		start := c.sites[0]
		name := fmt.Sprintf("@outline.%d.%d", pass, start)
		helper := len(helpers.nodes)
		helpers.Label(name)
		helpers.nodes[helper].ordinal = scratch.bind(name)
		for offset, sitePos := range pos[start : start+c.count] {
			n := a.nodes[sitePos]
			if a.multi {
				var seen *sourceSet
				// Prefer a short scan to clearing the index for small groups.
				if len(c.sites) >= 32 {
					seen = &scratch.sources
					seen.reset(n.also)
				}
				for _, site := range c.sites[1:] {
					n.mergeIndexed(a.nodes[pos[site+offset]], seen)
				}
			}
			// Identical encodings at other sites may need the carry.
			if n.bitTest {
				for _, site := range c.sites {
					n.bitTest = n.bitTest && a.nodes[pos[site+offset]].bitTest
				}
			}
			if n.label != "" && n.op != opLCALL {
				n.label = "@local." + n.label
				n.ordinal = scratch.bind(n.label)
			}
			helpers.nodes = append(helpers.nodes, n)
		}
		if c.tail {
			helpers.nodes[len(helpers.nodes)-1].op = opJMP
		} else {
			helpers.emit(opRET)
		}
		for _, i := range c.sites {
			for j := range c.count {
				used[i+j] = true
			}
			starts[i] = outlineReplacement{c.count, helper}
		}
	}
	scratch.helpers = helpers.nodes
	if len(helpers.nodes) == 0 {
		return false
	}
	// Each replacement consumes at least one instruction. Writing the
	// labels followed by one call cannot overtake the unread input.
	out := a.nodes[:0]
	src := 0
	for i := 0; i < len(pos); {
		r := starts[i]
		if r.count == 0 {
			// Copy the untouched span at the next replacement or at the end.
			i++
			continue
		}
		start := pos[i]
		n := a.nodes[start]
		out = append(out, a.nodes[src:start]...)
		i += r.count
		for j := start; j <= pos[i-1]; j++ {
			if a.nodes[j].kind == labelNode {
				out = append(out, a.nodes[j])
			}
		}
		n.kind, n.op, n.label, n.args = instructionNode, opLCALL, helpers.nodes[r.helper].label, nil
		n.ordinal = helpers.nodes[r.helper].ordinal
		out = append(out, n)
		src = pos[i-1] + 1
	}
	out = append(out, a.nodes[src:]...)
	a.nodes = append(out, helpers.nodes...)
	return true
}

// Placement determines which new calls can use ACALL. Compare the linked
// result of charging three bytes per call with an optimistic two-byte
// estimate and shared tails. Extra jumps can change nearby branch sizes.
func (a *Asm) buildOutlined(eligible map[string]bool, hot hotSet, m Map, memo *searchMemo, limit int, cost *pageCost) (ihex.Image, map[string]int, string, error) {
	prepare := func(b *Asm, compact bool) error {
		if compact {
			memo.outlineCalls(b, eligible, 2, m.HelperStack > 0)
			foldTails(b, hot)
			if m.HelperStack > 0 {
				if err := checkNested(b, m); err != nil {
					return err
				}
			}
		} else {
			memo.outlineCalls(b, eligible, 3, false)
		}
		for i := range b.nodes {
			if b.nodes[i].op == opLCALL {
				b.nodes[i].op = opCALL
			}
		}
		return nil
	}
	build := func(b *Asm, compact bool, cost *pageCost) (ihex.Image, map[string]int, string, error) {
		if err := prepare(b, compact); err != nil {
			return nil, nil, "", err
		}
		if memo != nil && memo.stats != nil {
			defer memo.stats.linking.measure()()
		}
		if cost != nil {
			measured, err := b.measurePages(memo, limit)
			*cost = measured
			return nil, nil, "", err
		}
		return b.placeWith(memo, limit)
	}
	if m.HelperStack > 0 {
		if limit == 0 || memo == nil || memo.scores.previous == nil || len(hot) != 0 || memo.schedule || memo.refineSize != 0 {
			return build(a, true, cost)
		}
		key, ok := memo.assemblyKey(a, eligible, nil)
		if !ok {
			return build(a, true, cost)
		}
		if floor := memo.scores.lookupScore(key, memo.stats); floor >= limit {
			memo.scores.record(key, floor)
			if memo.stats != nil {
				memo.stats.rejected.Add(1)
			}
			return nil, nil, "", errNoGain
		}
		img, labels, lst, err := build(a, true, cost)
		if err == nil {
			size := len(img)
			if cost != nil {
				size = cost.size
			}
			memo.scores.record(key, size)
		} else if err == errNoGain {
			memo.scores.record(key, limit)
		}
		return img, labels, lst, err
	}
	// Clone before starting either pass because both rewrite the stream.
	plain := Asm{owner: a.owner, nodes: append(a.owner.nodesFor(len(a.nodes)), a.nodes...), multi: a.multi}
	defer plain.releaseNodes()
	if cost != nil {
		var first, second pageCost
		var err, fail error
		memo.pair(func() { _, _, _, err = build(&plain, false, &first) }, func() { _, _, _, fail = build(a, true, &second) })
		pruned := err == errNoGain || fail == errNoGain
		// buildOutlined compares the two encodings on the classic target.
		if fail == nil && (err != nil || compareImages(second.output(), first.output()) < 0) {
			first, err = second, nil
		}
		// A skipped encoding could win on flash fit against a smaller
		// overflowing image. When the limit is within classic flash the
		// upper stack fits too, so neither can improve it.
		if pruned && (err != nil || limit <= (Map{}).Device().FlashBytes && first.end > (Map{}).Device().FlashBytes) {
			return nil, nil, "", errNoGain
		}
		*cost = first
		return nil, nil, "", err
	}
	var img, small ihex.Image
	var labels, syms map[string]int
	var lst, listing string
	var err, fail error
	memo.pair(func() { img, labels, lst, err = build(&plain, false, nil) }, func() { small, syms, listing, fail = build(a, true, nil) })
	if fail == nil && (err != nil || compareImages(Output{Image: small}, Output{Image: img}) < 0) {
		return small, syms, listing, nil
	}
	return img, labels, lst, err
}

// Bind asynchronous entry points before sharing machine code. Only C
// bodies with room for one return address on every incoming path may
// supply runs. The dispatcher and its stack copies have no such entry.
func (a *Asm) buildThreaded(eligible map[string]bool, hot hotSet, m Map, memo *searchMemo, limit int) (ihex.Image, map[string]int, string, error) {
	link := func(b *Asm) (ihex.Image, map[string]int, string, error) {
		foldTails(b, hot)
		for j := range b.nodes {
			if b.nodes[j].op == opLCALL {
				b.nodes[j].op = opCALL
			}
		}
		return b.buildBelow(limit)
	}
	delete(eligible, m.Scheduler.TickHandler)
	if len(eligible) == 0 {
		return link(a)
	}
	other := Asm{owner: a.owner, nodes: append(a.owner.nodesFor(len(a.nodes)), a.nodes...), multi: a.multi}
	defer other.releaseNodes()
	memo.outlineCalls(&other, eligible, 2, false)
	img, labels, lst, err := link(a)
	// Branch relaxation only adds bytes. An outlined alternative must
	// strictly beat a fitting image, including the unoutlined one.
	if err == nil && fitsFlash(Output{Map: m, Image: img}) {
		limit = len(img)
	}
	small, syms, listing, fail := link(&other)
	if fail == nil && (err != nil || compareImages(Output{Map: m, Image: small}, Output{Map: m, Image: img}) < 0) {
		return small, syms, listing, nil
	}
	return img, labels, lst, err
}
