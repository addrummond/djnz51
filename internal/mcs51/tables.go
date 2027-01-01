package mcs51

import (
	"fmt"

	"github.com/addrummond/djnz51/internal/ir"
)

// Match the XOR deltas from chainCases in source order. A dense table
// starts with the comparison against zero and has no holes or duplicates.
func denseCases(nodes []node, j int, next func(int) int, entries *[86]*node) ([]*node, int, int) {
	count, index, high := 0, 0, 0
	for {
		if j >= len(nodes) || nodes[j].op != opJZ || !nodes[j].caseTest ||
			index >= len(entries) || entries[index] != nil {
			return nil, j, 0
		}
		entries[index] = &nodes[j]
		high = max(high, index)
		count++
		j = next(j + 1)
		if j >= len(nodes) || nodes[j].op != opXRLI {
			break
		}
		index ^= nodes[j].args[0]
		j = next(j + 1)
	}
	if count < ir.MinTableCases || count != high+1 {
		return nil, j, 0
	}
	return entries[:count], j, index
}

// Build tables after outlining and stack analysis so those passes can
// follow all original control flow edges. Carry and DPTR are scratch
// across C statement boundaries. Check A separately after copy reuse.
func (a *Asm) switchTables() *Asm {
	targets := targetSets.Get().(map[string]bool)
	defer releaseTargets(targets)
	var dispatch map[string]bool
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.kind == instructionNode && n.label != "" {
			targets[n.label] = true
			if n.caseFirst && n.op == opJMP {
				if dispatch == nil {
					dispatch = map[string]bool{}
				}
				dispatch[n.label] = true
			}
		}
	}
	next := func(j int) int {
		for j < len(a.nodes) && a.nodes[j].kind == labelNode && !targets[a.nodes[j].label] {
			j++
		}
		return j
	}
	b := &Asm{owner: a.owner}
	start := 0
	for i, n := range a.nodes {
		// A case-first switch can jump directly to the zero test with
		// the selector already in A, e.g. after masking a byte.
		inA := n.kind == labelNode && dispatch[n.label]
		if i < start || n.op != opMOVAR && !inA {
			continue
		}
		first := next(i + 1)
		if first == len(a.nodes) || !a.nodes[first].caseTest {
			continue
		}
		var cases [86]*node // The largest three-byte entry offset is 255.
		entries, j, last := denseCases(a.nodes, first, next, &cases)
		if entries == nil {
			continue
		}
		k := j
		for k < len(a.nodes) && a.nodes[k].kind == labelNode {
			k++
		}
		if k == len(a.nodes) {
			continue
		}
		returns := returnTail(a.nodes[k:])
		if !returns && (a.nodes[k].op != opJMP || !a.nodes[k].caseTest) {
			continue
		}
		if b.nodes == nil {
			b.nodes = a.takeBuffer(len(a.nodes))
		}
		b.nodes = append(b.nodes, a.nodes[start:i+1]...)
		for _, m := range a.nodes[i+1 : j] {
			if m.kind == labelNode {
				b.nodes = append(b.nodes, m)
			}
		}
		b.currentLine, b.origin = n.line, n.origin
		b.emit(opCJNE, len(entries), 0) // Set carry iff A < count.
		start = j
		shared := true
		for _, entry := range entries[1:] {
			if entry.label != entries[0].label {
				shared = false
				break
			}
		}
		// A switch without a default may return on a miss. Restore the
		// accumulator's final XOR delta on that path, before any shared label.
		miss := fmt.Sprintf("@switch.miss.%d", i)
		if shared {
			b.jump(opJC, entries[0].label)
			if returns {
				b.emit(opXRLI, last)
			}
			continue
		}
		// Target a shared default jump at its label. Bypass and
		// remove the jump only when it has no other predecessors.
		if returns {
			b.jump(opJNC, miss)
		} else {
			b.jump(opJNC, a.nodes[j].label)
			if j == k {
				start++
			}
		}
		// Triple the selector for LJMP entries. If no register copy
		// is available, borrow DPL before installing the table base.
		table := fmt.Sprintf("@switch.%d", i)
		if inA {
			b.emit(opMOVDA, 0x82)
			b.emit(opADD, 0x82)
			b.emit(opADD, 0x82)
			b.jump(opMOVDPTR, table)
		} else {
			b.jump(opMOVDPTR, table)
			b.emit(opADDR, n.args[0])
			b.emit(opADDR, n.args[0])
		}
		b.emit(opJMPAtAPlusDPTR)
		b.Label(table)
		for _, entry := range entries {
			b.currentLine, b.origin = entry.line, entry.origin
			b.jump(opLJMP, entry.label)
		}
		if returns {
			b.Label(miss)
			b.emit(opXRLI, last)
		}
	}
	if start == 0 {
		return nil
	}
	b.nodes = append(b.nodes, a.nodes[start:]...)
	return b
}

// A fallthrough default can set a result or clear a saved state before
// returning. No instruction in this suffix may consume the CJNE carry.
func returnTail(nodes []node) bool {
	for _, n := range nodes {
		if n.kind == labelNode {
			continue
		}
		switch n.op {
		case opRET:
			return true
		case opMOVDI, opMOVRI, opMOVAI, opCLR_A, opMOVDA, opMOVRA, opMOVAR:
		default:
			return false
		}
	}
	return false
}
