package mcs51

import (
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"strings"
)

// Register promotion can expose shorter moves and new fallthroughs.
// Keep the stopping rule global. A length-preserving change can expose
// another rewrite if a different function triggers the next sweep.
func (a *Asm) cleanRegisters(m *searchMemo, forward bool) {
	if m != nil && len(a.nodes) >= 512 && !a.skipPeephole && peepholeAllowed(a) {
		if m.parent != nil {
			m = m.parent
		}
		if a.cleanFunctions(m, forward) {
			return
		}
	}
	a.cleanupPasses(forward, nil)
}

func (a *Asm) cleanupPasses(forward bool, first func()) {
	if forward {
		forwardRegisters(a)
	}
	for pass := range 6 {
		before := len(a.nodes)
		simplifyBranches(a)
		forwardRegisters(a)
		peephole(a)
		if pass == 0 && first != nil {
			first()
		}
		if before == len(a.nodes) {
			break
		}
	}
}

type cleanupBody struct {
	start, end int // Entry label through RET, excluding the end label.
	keep       int // Number of nodes retained for a stable body.
	key        digest
	hit        bool
}

func (n *node) externalOperand() bool {
	return n.op == opLCALL || n.op == opCALL || n.op == opMOVDPTR && n.label != ""
}

// A return on each side isolates register and carry liveness. Check both
// ends of each branch, including branches into the middle of a function.
// Calls and address constants can refer to the entry but never transfer
// liveness across it. Keep their references visible during every sweep.
// Use one-based source indices to distinguish a reference at zero from
// the absence of an edge. The next sweep reuses the label scratch.
func (a *Asm) cleanupBodies(dest []cleanupBody) []cleanupBody {
	r := a.refs
	limits := resizeScratch(&r.next, 2*len(r.positions))
	clear(limits)
	clear(r.targets)
	lo, hi := limits[:len(r.positions)], limits[len(r.positions):]
	for i := range a.nodes {
		n := &a.nodes[i]
		id := n.ordinal
		if id == 0 {
			continue
		}
		if n.kind == labelNode {
			r.positions[id] = i
		} else if n.externalOperand() {
			r.targets[id] = true
		} else {
			if lo[id] == 0 {
				lo[id] = i + 1
			}
			hi[id] = i + 1
		}
	}
	start, last, target := 0, -1, -1
	left, right := 0, 0
	keep := 2 // Entry and return.
	ready := false
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.kind == instructionNode {
			if n.op == opNone || len(n.args) >= 64 || n.label == "@irq.return" {
				ready = false
			}
			last = i
			if n.externalOperand() {
				keep++
			} else if n.ordinal != 0 && n.label != "" {
				to := r.positions[n.ordinal]
				left = min(left, to)
				right = max(right, to)
			}
			continue
		}
		if n.kind != labelNode {
			ready = false
			continue
		}
		if id := n.ordinal; id != 0 {
			if i != start && r.targets[id] {
				ready = false
			}
			if lo[id] != 0 {
				left = min(left, lo[id]-1)
				right = max(right, hi[id]-1)
				target = i
			}
		}
		if !n.marker && strings.HasPrefix(n.label, "@end.") {
			ret := last >= start && a.nodes[last].op == opRET && target <= last
			if ready && ret && i-start >= 16 && left >= start && right <= last {
				dest = append(dest, cleanupBody{start: start, end: i, keep: keep})
			}
			start = i + 1
			left, right = start, start
			keep = 2
			ready = ret && start < len(a.nodes) && a.nodes[start].kind == labelNode
		}
	}
	return dest
}

// The cached fact is that a complete sweep leaves this body unchanged.
// Encode branch destinations as local offsets. Source locations, label
// numbers and optimization notes always come from the current assembly.
func (a *Asm) cleanupKey(buf []byte, r cleanupBody, forward bool) ([]byte, digest) {
	b := append(buf[:0], boolValue(a.extended), boolValue(forward))
	for i := r.start; i < r.end; i++ {
		n := &a.nodes[i]
		if n.kind == labelNode {
			b = append(b, 0)
			continue
		}
		b = append(b, byte(n.op), n.callLive, byte(len(n.args))|boolValue(n.preservesRegisters)<<7|boolValue(n.label != "")<<6)
		if n.label != "" && !n.externalOperand() {
			b = binary.AppendVarint(b, int64(a.refs.positions[n.ordinal]-r.start))
		}
		if n.op == opINLINE {
			b = append(b, byte(n.inline().reads[0]))
		}
		for _, x := range n.args {
			b = binary.AppendVarint(b, int64(x))
		}
	}
	return b, sha256.Sum256(b)
}

// Leave a function's entry, outgoing references and RET in the working
// stream. No branch can enter the omitted instructions. The remaining
// program still has the original call targets and fallthrough barriers.
func (a *Asm) cleanFunctions(m *searchMemo, forward bool) bool {
	var local [128]cleanupBody
	bodies := a.cleanupBodies(local[:0])
	if len(bodies) == 0 {
		return false
	}
	buf, _ := layoutBuffers.Get().([]byte)
	var hits, checks, removed int
	for i := range bodies {
		r := &bodies[i]
		buf, r.key = a.cleanupKey(buf, *r, forward)
		checks += r.end - r.start
		if _, ok := m.cleanup.Load(r.key); ok {
			r.hit = true
			hits += r.end - r.start
			removed += r.end - r.start - r.keep
		}
	}
	layoutBuffers.Put(buf[:0])
	if m.stats != nil {
		m.stats.cleanupHits.Add(int64(hits))
		m.stats.cleanupChecks.Add(int64(checks))
	}
	work := Asm{owner: a.owner, extended: a.extended, multi: a.multi, refs: a.refs}
	// Branch simplification often leaves a spare array. Give it to
	// the compacted sweep while the original holds the skipped bodies.
	work.nodes = a.takeBuffer(len(a.nodes) - removed)
	defer work.releaseNodes()
	start := 0
	for _, r := range bodies {
		if !r.hit {
			continue
		}
		work.nodes = append(work.nodes, a.nodes[start:r.start+1]...)
		for i := r.start + 1; i < r.end; i++ {
			n := &a.nodes[i]
			if n.externalOperand() {
				work.nodes = append(work.nodes, *n)
			}
		}
		work.nodes = append(work.nodes, node{op: opRET})
		start = r.end
	}
	work.nodes = append(work.nodes, a.nodes[start:]...)
	work.cleanupPasses(forward, func() { m.recordStable(bodies, a.nodes, work.nodes) })
	a.forwardedAdds = a.forwardedAdds.union(work.forwardedAdds)
	a.restoreBodies(bodies, work.nodes, removed)
	return true
}

func (m *searchMemo) recordStable(bodies []cleanupBody, before, after []node) {
	for i := range after {
		if len(bodies) == 0 {
			return
		}
		n := &after[i]
		if n.kind != labelNode || n.marker || n.label != before[bodies[0].start].label {
			continue
		}
		r := bodies[0]
		bodies = bodies[1:]
		if !r.hit && sameSweep(after[i:], before[r.start:r.end+1]) && m.cleanupBudget.admit(&m.cleanup, 96, 8<<20) {
			m.cleanup.Store(r.key, struct{}{})
		}
	}
}

// Most sweeps only shorten the assembly. If an earlier carry-mask
// expansion would overwrite a later body, switch to separate storage.
func (a *Asm) restoreBodies(bodies []cleanupBody, work []node, removed int) {
	out := a.nodes[:0]
	separate := false
	start := 0
	for _, r := range bodies {
		if !r.hit {
			continue
		}
		i := start
		for work[i].kind != labelNode || work[i].label != a.nodes[r.start].label {
			i++
		}
		if !separate && len(out)+i-start > r.start {
			out = append(a.takeBuffer(len(work)+removed), out...)
			separate = true
		}
		out = append(out, work[start:i]...)
		out = append(out, a.nodes[r.start:r.end]...)
		start = i + r.keep
	}
	out = append(out, work[start:]...)
	if separate {
		a.replaceNodes(out)
	} else {
		a.nodes = out
	}
}

// Check the first sweep, including length-preserving rewrites. Forwarding
// removes at least one node. The only expanding rewrite consumes SUBB,
// which these sweeps never introduce. Matching opcodes rule out a hidden
// expansion and deletion that cancel out in the total length.
func sameSweep(after, before []node) bool {
	if len(after) < len(before) || after[len(before)-1].label != before[len(before)-1].label {
		return false
	}
	for i := range before {
		p, q := &before[i], &after[i]
		if p.op != q.op || p.kind != q.kind || p.ordinal != q.ordinal || p.callLive != q.callLive || !slices.Equal(p.args, q.args) {
			return false
		}
	}
	return true
}
