package mcs51

// Arithmetic instructions also change PSW. Leave code with explicit
// accesses to that byte or its bits alone. PUSH/POP in interrupt wrappers
// save and restore the interrupted state independently of this analysis.
func peephole(a *Asm) {
	if a.skipPeephole || !peepholeAllowed(a) {
		return
	}
	refs := a.registerIndex()
	targets := refs.refresh(a.nodes)
	shortenArithmetic(a, refs.positions, targets)
	if combineImmediates(a, targets) >= 2 {
		reuseDivision(a, targets)
	}
	if a.extended {
		reuseDPTR(a, targets)
	}
}

func peepholeAllowed(a *Asm) bool {
	// Between binding and release the register passes can remove an
	// explicit PSW access, but cannot introduce one. Only cache success.
	if a.refs != nil && a.refs.peepholeSafe {
		return true
	}
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.op == opCJNE && n.label == "" {
			return false
		}
		switch n.op {
		case opMOVCBIT, opMOVBITC, opSETBIT, opCPLBIT, opCLRBIT, opJB, opJNB:
			if n.args[0]&0xf8 == 0xd0 {
				return false
			}
		case opORLDI, opANLDI, opXRLDI:
			if n.args[0] == 0xd0 {
				return false
			}
		default:
			for _, v := range n.args[:directArgs(*n)] {
				if v == 0xd0 {
					return false
				}
			}
		}
	}
	if a.refs != nil {
		a.refs.peepholeSafe = true
	}
	return true
}

func shortenArithmetic(a *Asm, positions []int, targets []bool) {
	nodes := a.nodes
	var live []bool
	carryNeeded := func(j int) bool {
		if live == nil {
			live = carryLive(nodes, func(n *node) (int, bool) {
				i := positions[n.ordinal]
				return i, n.ordinal != 0 && i < len(nodes) && nodes[i].kind == labelNode && nodes[i].ordinal == n.ordinal
			})
		}
		return live[j+1]
	}
	// Keep the original node indices for carry liveness. Allocate an output
	// buffer only if a shorter encoding needs a different instruction count.
	var out []node
	start := 0
	removeAt := func(i int) {
		if out == nil {
			out = a.takeBuffer(len(nodes))
		}
		out = append(out, nodes[start:i]...)
		start = i + 1
	}
	prev, before := -1, -1
	for j := range nodes {
		n := &nodes[j]
		if n.kind == labelNode && !targets[n.ordinal] {
			continue
		}
		switch n.op {
		case opSUBBI:
			// With no incoming borrow, subtracting zero preserves both A
			// and carry. Leave the clear for any following borrow consumer.
			if n.args[0] == 0 && prev >= 0 && nodes[prev].op == opCLR {
				if !carryNeeded(j) {
					removeAt(prev)
				}
				removeAt(j)
				before, prev = -1, -1
				continue
			}
		case opADDI:
			add := n.args[0]
			switch add {
			case 0:
				// Adding zero preserves A and clears carry. Once the instruction
				// is gone, leave matches across the gap to the next pass.
				if !carryNeeded(j) {
					removeAt(j)
					before, prev = -1, -1
					continue
				}
				nodes[j].op, nodes[j].args = opCLR, nil
			case 1, 255:
				if !carryNeeded(j) {
					nodes[j].op, nodes[j].args = opINCA, nil
					if add == 255 {
						nodes[j].op = opDECA
					}
				}
			}
		case opADDCI, opADDCR, opADDC:
			clearAt := prev
			if prev >= 0 && nodes[prev].op == opMOVAR {
				clearAt = before
			}
			if clearAt >= 0 && nodes[clearAt].op == opCLR {
				removeAt(clearAt)
				if a.multi {
					nodes[j].mergeSources(nodes[clearAt])
				}
				switch n.op {
				case opADDCI:
					nodes[j].op = opADDI
				case opADDCR:
					nodes[j].op = opADDR
				case opADDC:
					nodes[j].op = opADD
				}
			}
		case opADD, opSUBB, opRLC:
			// A register copy doubles A in one byte, shifting bit 7 into
			// carry for the next limb. ADD also sets AC and OV.
			copyAt, clearAt := prev, prev
			if n.op == opRLC {
				if before < 0 {
					break
				}
				if nodes[prev].op == opCLR {
					copyAt = before
				} else if nodes[before].op == opCLR {
					clearAt = before
				} else {
					break
				}
			} else if n.args[0] != acc {
				break
			}
			if copyAt < 0 || (nodes[copyAt].op != opMOVAR && nodes[copyAt].op != opMOVRA) {
				break
			}
			if n.op == opSUBB {
				// Subtracting the identical register leaves just the negated borrow.
				nodes[j].op, nodes[j].args = opSUBBR, nodes[copyAt].args
				nodes[j].shiftMask = 255
				break
			}
			if n.op == opRLC {
				removeAt(clearAt)
				if a.multi {
					nodes[j].mergeSources(nodes[clearAt])
				}
			}
			nodes[j].op, nodes[j].args = opADDR, nodes[copyAt].args
			nodes[j].shiftMask = 0xfe
		case opANLI:
			if prev < 0 || nodes[prev].op != opSUBB || nodes[prev].args[0] != acc {
				break
			}
			rot, last := carryMaskOps(n.args[0])
			if rot == opNone || carryNeeded(j) {
				break
			}
			// Move carry into one end of a zero byte, then to the selected bit.
			removeAt(prev)
			zero := nodes[prev]
			zero.op, zero.args = opCLR_A, nil
			out = append(out, zero, node{op: rot, line: n.line, origin: n.origin})
			nodes[j].shiftMask = byte(n.args[0])
			nodes[j].op, nodes[j].args = last, nil
		}
		before, prev = prev, j
	}
	if out != nil {
		a.replaceNodes(append(out, nodes[start:]...))
	}
}

func carryMaskOps(mask int) (opcode, opcode) {
	switch mask {
	case 2:
		return opRLC, opRL_A
	case 8:
		return opRRC, opSWAP_A
	case 16:
		return opRLC, opSWAP_A
	case 64:
		return opRRC, opRR_A
	}
	return opNone, opNone
}

// Count remaining divisions during compaction so that a unique DIV
// does not trigger another full sweep.
func combineImmediates(a *Asm, targets []bool) int {
	divisions := 0
	out := a.nodes[:0]
	prev := -1
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.kind == labelNode {
			if targets[n.ordinal] {
				prev = -1
			}
			out = retainNode(out, a.nodes, i)
			continue
		}
		if n.op == opDIVAB {
			divisions++
		}
		if prev >= 0 {
			p := &out[prev]
			// Both forms copy incoming carry to bit 0 and clear carry.
			if p.op == opCLR_A && n.op == opADDCI && n.args[0] == 0 {
				n.op = opRLC
				n.args = nil
			}
			if p.op == n.op && (n.op == opORLI || n.op == opXRLI || n.op == opANLI) {
				x, y := p.args[0], n.args[0]
				switch n.op {
				case opORLI:
					x |= y
				case opANLI:
					x &= y
				case opXRLI:
					x ^= y
				}
				p.args = []int{x}
				if a.multi {
					p.mergeSources(*n)
				}
				continue
			}
		}
		prev = len(out)
		out = retainNode(out, a.nodes, i)
	}
	a.nodes = out
	return divisions
}

// DIV AB leaves both quotient and remainder available. Saving the
// quotient in another register preserves A, B and all arithmetic flags.
// A repeated division of the same register by the same nonzero constant
// therefore has no effect. Keep labels for source and debugger mappings.
func reuseDivision(a *Asm, targets []bool) {
	out := a.nodes[:0]
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.op == opDIVAB {
			var pos [6]int
			k := len(pos)
			for j := len(out) - 1; j >= 0 && k > 0; j-- {
				p := out[j]
				if p.kind == labelNode && !targets[p.ordinal] {
					continue
				}
				if p.kind != instructionNode {
					break
				}
				k--
				pos[k] = j
			}
			if k == 0 {
				x, b, div, save, y, d := out[pos[0]], out[pos[1]], out[pos[2]], out[pos[3]], out[pos[4]], out[pos[5]]
				if x.op == opMOVAR && y.op == opMOVAR && x.args[0] == y.args[0] &&
					b.op == opMOVDI && d.op == opMOVDI && b.args[0] == 0xf0 && d.args[0] == 0xf0 && b.args[1] != 0 && b.args[1] == d.args[1] &&
					div.op == opDIVAB && save.op == opMOVRA && save.args[0] != x.args[0] {
					if a.multi {
						out[pos[0]].mergeSources(y)
						out[pos[1]].mergeSources(d)
						out[pos[2]].mergeSources(*n)
					}
					out = append(out[:pos[5]], out[pos[5]+1:]...)
					out = append(out[:pos[4]], out[pos[4]+1:]...)
					continue
				}
			}
		}
		out = retainNode(out, a.nodes, i)
	}
	a.nodes = out
}

// A run of adjacent XDATA accesses can advance DPTR in one byte, even
// across a page boundary. Track only explicit constant addresses in a
// straight-line run. In particular, calls, inline assembly, writes to
// SFRs and labels reachable by a branch invalidate this fact.
func reuseDPTR(a *Asm, targets []bool) {
	out := a.nodes[:0]
	known := -1
	last := -1
	for i := range a.nodes {
		n := &a.nodes[i]
		switch {
		case n.kind == labelNode && !targets[n.ordinal]:
		case n.kind != instructionNode || n.inline() != nil:
			known = -1
		case n.op == opMOVDPTR && n.label == "" && len(n.args) == 1:
			addr := n.args[0]
			if known == addr {
				if a.multi {
					out[last].mergeSources(*n)
				}
				continue
			}
			if known >= 0 && addr == known+1 {
				n.op, n.args = opINCDPTR, nil
			}
			known, last = addr, len(out)
		case n.op == opINCDPTR && known >= 0:
			known, last = (known+1)&65535, len(out)
		default:
			switch n.op {
			case opMOVXAAtDPTR, opMOVXAtDPTRA, opMOVAI, opCLR_A, opMOVAR, opMOVRA, opMOVRI, opMOVAD, opMOVRD, opMOVAAtR0, opMOVAtR0A, opMOVAtR0I, opMOVC:
			case opMOVDD, opMOVDA, opMOVDR, opMOVDI:
				if n.args[0] >= 128 {
					known = -1
				}
			default:
				known = -1
			}
		}
		out = retainNode(out, a.nodes, i)
	}
	a.nodes = out
}
