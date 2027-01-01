package mcs51

// Simplify branches within a function before measuring relative ranges.
// Only skip over source labels if no other path enters the second jump.
func simplifyBranches(a *Asm) {
	refs := a.registerIndex()
	next := resizeScratch(&refs.next, len(a.nodes)+1)
	next[len(a.nodes)] = len(a.nodes)
	for i := len(a.nodes) - 1; i >= 0; i-- {
		n := &a.nodes[i]
		next[i] = i
		if n.kind == labelNode {
			next[i] = next[i+1]
			if n.ordinal != 0 {
				refs.positions[n.ordinal] = next[i]
			}
		}
	}
	entry := resizeScratch(&refs.entry, len(next))
	clear(entry)
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.kind == instructionNode && n.label != "" {
			entry[refs.positions[n.ordinal]] = true
		}
	}

	// Most later sweeps leave the stream intact. Copy only on the
	// first edit, preserving original destinations for backward jumps.
	var out []node
	start := 0
	remove := func(i int) {
		if out == nil {
			out = a.takeBuffer(len(a.nodes))
		}
		out = append(out, a.nodes[start:i]...)
		start = i + 1
	}
	skip := -1
	for i := range a.nodes {
		n := &a.nodes[i]
		if i == skip {
			remove(i)
			continue
		}
		inv := inverseBranch(n.op)
		// Routine placement can separate a handler from the shared exit.
		if (n.op == opJMP || inv != opNone) && n.label != "@irq.return" {
			dst, j := refs.positions[n.ordinal], next[i+1]
			if dst == j {
				remove(i)
				continue
			}
			if inv != opNone && j < len(a.nodes) && !entry[j] && a.nodes[j].op == opJMP && next[j+1] == dst {
				n := *n
				n.op, n.label, n.ordinal = inv, a.nodes[j].label, a.nodes[j].ordinal
				n.caseTest = false // The new target has different accumulator liveness.
				skip = j
				remove(i)
				out = append(out, n)
			} else if n.op == opJMP && dst < len(a.nodes) && a.nodes[dst].op == opRET {
				n := *n
				n.op, n.label, n.ordinal = opRET, "", 0
				n.callLive = a.nodes[dst].callLive
				remove(i)
				out = append(out, n)
			}
		}
	}
	if out != nil {
		a.replaceNodes(append(out, a.nodes[start:]...))
	}
}

func inverseBranch(op opcode) opcode {
	switch op {
	case opJC:
		return opJNC
	case opJNC:
		return opJC
	case opJZ:
		return opJNZ
	case opJNZ:
		return opJZ
	}
	return opNone
}
