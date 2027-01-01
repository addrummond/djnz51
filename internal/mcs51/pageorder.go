package mcs51

import (
	"strings"
	"sync"
)

type pageLabel uint8

const (
	ordinaryLabel pageLabel = iota
	helperEntry
	routineEnd
	interruptEntry
	sharedTail
)

// A permutation moves these pointer-free records. The seed owns the
// instruction operands, source information and labels for every search.
type pageStep struct {
	index, symbol uint32
	base          int32 // Short width, or the address for an origin.
	op            opcode
	kind          nodeKind
	branchForm
	entry bool
	class pageLabel
}

// Seeds can have different instructions at the same position. Keep a
// permutation attached to the seed it indexes, even after a local retry.
func (o *pageOrder) prepare(dst *[]pageStep, numbered bool) {
	steps := resizeScratch(dst, len(o.asm.nodes))
	var names map[string]int
	if !numbered {
		names = borrowLabels()
		defer releaseLabels(names)
		for i := range o.asm.nodes {
			n := &o.asm.nodes[i]
			if n.kind == labelNode {
				names[n.label] = i + 1
			}
		}
	}
	for i := range steps {
		n := &o.asm.nodes[i]
		v := pageStep{index: uint32(i), symbol: uint32(n.symbol), kind: n.kind, op: n.op, branchForm: n.branchForm, entry: n.pageEntry}
		if names != nil && n.label != "" {
			v.symbol = uint32(names[n.label])
			v.entry = n.kind == labelNode && names["@end."+n.label] != 0
		}
		switch n.kind {
		case instructionNode:
			v.base = int32(n.shortWidth())
		case labelNode:
			// Classify once per seed. Biased sweeps permute the records without
			// chasing source nodes or decoding the same label prefixes again.
			switch {
			case helperLabel(n.label):
				v.class = helperEntry
			case strings.HasPrefix(n.label, "@end."):
				v.class = routineEnd
			case strings.HasPrefix(n.label, "@irq."):
				v.class = interruptEntry
			case strings.HasPrefix(n.label, "@tail."):
				v.class = sharedTail
			}
		case orgNode:
			v.base = int32(n.org)
		}
		steps[i] = v
	}
	o.steps = steps
}

func (o pageOrder) target(v *pageStep) int {
	if len(o.symbols.positions) > 0 {
		return o.symbols.pcs[o.symbols.positions[v.symbol]]
	}
	// Before the first permutation each symbol is the one-based
	// position of its label, including in the packed seed.
	if v.symbol != 0 {
		return o.symbols.pcs[v.symbol-1]
	}
	return o.symbols.names[o.asm.nodes[v.index].label]
}

func (o pageOrder) retry(dst []pageStep) []pageStep {
	var alt []pageStep
	for i := range o.steps {
		n := &o.steps[i]
		if n.longBranch && (n.op == opCALL || n.op == opJMP) && (o.symbols.pcs[i]+2)>>11 == o.target(n)>>11 {
			if alt == nil {
				alt = append(dst[:0], o.steps...)
			}
			alt[i].longBranch = false
		}
	}
	return alt
}

type orderBuffer struct {
	owner          *assemblyBuffers
	steps          []pageStep
	pcs, positions []int
}

var orderBuffers = sync.Pool{New: func() any { return new(orderBuffer) }}

func (p *assemblyBuffers) borrowOrder(n int) *orderBuffer {
	var b *orderBuffer
	if p == nil {
		b = orderBuffers.Get().(*orderBuffer)
	} else if b = reuseBuffer(p, &p.orders); b == nil {
		b = &orderBuffer{owner: p}
	}
	resizeScratch(&b.steps, n)
	resizeScratch(&b.pcs, n)
	resizeScratch(&b.positions, n+1)
	return b
}

func (b *orderBuffer) release() {
	if cap(b.steps) > maxPooledNodes {
		return
	}
	if b.owner == nil {
		orderBuffers.Put(b)
	} else {
		bytes := pageStepBytes*cap(b.steps) + 8*(cap(b.pcs)+cap(b.positions))
		retainBuffer(b.owner, &b.owner.orders, b, bytes)
	}
}

// Each ordering is a permutation of the validated seed. Only symbolic
// operands depend on the new addresses. Check them before another sweep
// can use this order as its starting point.
func (b *orderBuffer) measure(src *Asm, steps []pageStep, limit int) pageOrder {
	if len(steps) == 0 {
		return pageOrder{}
	}
	plan := relaxPlans.Get().(*relaxPlan)
	defer relaxPlans.Put(plan)
	widths := resizeScratch(&plan.widths, len(steps))
	plan.branches = plan.branches[:0]
	pc, total := 0, 0
	for i := range steps {
		n := &steps[i]
		switch n.kind {
		case orgNode:
			pc = int(n.base)
			widths[i] = ^pc
			continue
		case labelNode:
			if pc > 0xffff {
				return pageOrder{}
			}
			b.positions[n.symbol] = i
			b.pcs[i] = pc
			widths[i] = 0
		case instructionNode:
			if n.symbol != 0 {
				plan.branches = append(plan.branches, branchEdge{from: i})
			}
			w := n.width(n.op, int(n.base))
			widths[i], b.pcs[i] = w, pc
			pc += w
			total += w
			if pc > 0x10000 {
				return pageOrder{}
			}
		}
	}
	plan.positions = b.positions
	err := plan.relax(src, steps, nil, b.pcs, total, limit)
	plan.positions = nil
	if err != nil {
		return pageOrder{}
	}
	for _, e := range plan.branches {
		v := &steps[e.from]
		n := src.nodes[v.index]
		n.branchForm = v.branchForm
		var buf instructionBuffer
		data, err := buf.encodeTarget(n, b.pcs[e.from], b.pcs[e.to], true)
		if err != nil || len(data) != widths[e.from] {
			return pageOrder{}
		}
	}
	size, end := 0, 0
	unordered := false
	for i, w := range widths {
		if w <= 0 {
			continue
		}
		size += w
		unordered = unordered || b.pcs[i] < end
		end = max(end, b.pcs[i]+w)
	}
	if unordered && src.checkOverlap(b.pcs, widths) != nil {
		return pageOrder{}
	}
	return pageOrder{asm: src, steps: steps, size: size, symbols: pageSymbols{positions: b.positions, pcs: b.pcs, end: end}}
}
