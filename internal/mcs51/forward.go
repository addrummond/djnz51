package mcs51

import "sync"

// Track only bank-zero R2..R7. R0 and R1 can also be implicit pointer
// operands. Calls keep incoming arguments and any registers reserved
// by the caller. RET preserves R4..R7 and any additional result bytes.
func liveBefore(n *node, live byte) byte {
	reg := func(i int) byte { return (1 << n.args[i]) & 0xfc }
	switch n.op {
	case opINLINE:
		return live | byte(n.inline().reads[0])&0xfc
	case opLCALL, opCALL:
		if n.preservesRegisters {
			return live
		}
		return 0x38 | n.callLive
	case opRET:
		return 0xf0 | n.callLive
	case opMOVDI, opMOVDA, opMOVRI, opMOVRA, opMOVDAtR0:
		return live &^ reg(0)
	case opMOVDD, opMOVRD, opMOVDR:
		return live&^reg(0) | reg(1)
	case opMOVAR, opMOVAtR0D, opMOVAtR1D, opADDR, opADDCR, opSUBBR, opANLR, opORLR, opXRLR, opDECR, opINCR:
		return live | reg(0)
	case opMOVAI, opADDI, opADDCI, opSUBBI, opANLI, opORLI, opXRLI, opMOVAtR0I, opCJNE, opMOVCBIT, opMOVBITC, opSETBIT, opCLRBIT, opCPLBIT, opDB:
		// Immediate values and bit addresses never alias bank-zero registers.
		return live
	case opMOVR6A:
		return live &^ 0x40
	case opXCHR6:
		return live | 0x40
	}
	// Treat any unclassified reference as a read, even an immediate.
	for _, arg := range n.args {
		live |= (1 << arg) & 0xfc
	}
	return live
}

func forwardRegisters(a *Asm) {
	refs := a.registerIndex()
	if refs.rawCJNE {
		return
	}
	refs.refresh(a.nodes)
	live := registerLiveness(a, refs.positions, nil)
	out := a.nodes[:0]
	older, prev := -1, -1
	// Until the first deletion the output already occupies its final
	// position. Avoid copying the entire node on unchanged sweeps.
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.kind != instructionNode {
			if n.kind != labelNode || refs.targets[n.ordinal] {
				older, prev = -1, -1
			}
		} else {
			if older >= 0 && foldRegisterSetup(&out[older], &out[prev], n, live[i+1], a.multi) {
				out = append(out[:older], out[older+1:]...)
				prev--
				if n.op == opADDI {
					a.forwardedAdds.include(n.args[0])
					out = append(out[:prev], out[prev+1:]...)
					prev = -1
				}
				older = -1
			}
			if prev >= 0 && foldRegisterMove(&out[prev], n, live[i+1]) {
				if out[prev].op == opNone {
					out = append(out[:prev], out[prev+1:]...)
					older, prev = -1, -1
				}
				continue
			}
			older, prev = prev, len(out)
		}
		out = retainNode(out, a.nodes, i)
	}
	a.nodes = out
}

// Normalize inputs before matching shared sequences. A register copied
// just for a single read can be bypassed across independent setup. When
// an immediate and A are added, let ADD consume the immediate directly.
func foldRegisterSetup(first, setup, read *node, live byte, multi bool) bool {
	if first.op != opMOVRD && first.op != opMOVRA {
		return false
	}
	r := first.args[0]
	if r < 2 || r > 7 || live&(1<<r) != 0 {
		return false
	}
	switch {
	case first.op == opMOVRD && (setup.op == opMOVAI || setup.op == opCLR_A) && read.op == opADDR && read.args[0] == r:
		// Loading A leaves the source register available for ADD.
		src := first.args[1]
		if src > 7 {
			return false
		}
		read.args = []int{src}
	case first.op == opMOVRD && read.op == opMOVAR && read.args[0] == r:
		src := first.args[1]
		if src > 7 || !(setup.op == opMOVDPTR || setup.op == opMOVRI && setup.args[0] != src && setup.args[0] != r) {
			return false
		}
		read.args = []int{src}
	case first.op == opMOVRA && (setup.op == opMOVAI || setup.op == opCLR_A) && read.op == opADDR && read.args[0] == r:
		read.op, read.args = opADDI, setup.args
		if setup.op == opCLR_A {
			// ADD #0 retains the arithmetic flags of adding the saved A to zero.
			read.args = []int{0}
		}
		if multi {
			read.mergeSources(*setup)
		}
	default:
		return false
	}
	if multi {
		read.mergeSources(*first)
	}
	return true
}

// Fold two moves through one register, preserving the source read and
// destination write. A store followed by an accumulator reload needs
// neither instruction when the register dies at the reload.
func foldRegisterMove(p, n *node, live byte) bool {
	if p.op != opMOVRA && p.op != opMOVRD && p.op != opMOVRI {
		return false
	}
	r := p.args[0]
	if r < 2 || r > 7 {
		return false
	}
	dead := live&(1<<r) == 0
	if n.op == opMOVAR && n.args[0] == r {
		if p.op == opMOVRA {
			if dead {
				p.op = opNone
			}
			return true
		}
		if !dead {
			return false
		}
		if p.op == opMOVRI {
			p.op = opMOVAI
		} else {
			p.op = opMOVAD
		}
		p.args = p.args[1:]
		return true
	}
	if !dead || (n.op != opMOVDR && n.op != opMOVRD) || n.args[1] != r {
		return false
	}
	d := n.args[0]
	switch p.op {
	case opMOVRA:
		p.op = opMOVDA
		p.args = []int{d}
	case opMOVRD:
		p.op = opMOVDD
		p.args = []int{d, p.args[1]}
	case opMOVRI:
		p.op = opMOVDI
		p.args = []int{d, p.args[1]}
	}
	shortenRegister(p)
	return true
}

func registerLiveness(a *Asm, positions []int, results map[int]byte) []byte {
	// Solve backwards across both branch successors until loop headers
	// agree with their back edges.
	var live []byte
	if a.refs != nil {
		live = resizeScratch(&a.refs.live, len(a.nodes)+1)
		clear(live)
	} else {
		live = make([]byte, len(a.nodes)+1)
	}
	solveLive(live, func(e branchEdge) bool { return live[e.to]&^live[e.from] != 0 }, func(i int) (byte, int) {
		n := &a.nodes[i]
		target := -1
		mask := live[i+1]
		switch n.op {
		case opRET:
			if r, ok := results[i]; ok {
				mask = r | n.callLive
			} else {
				mask = liveBefore(n, mask)
			}
		case opJMP, opSJMP, opLJMP:
			target = positions[n.ordinal]
			mask = live[target]
		case opJZ, opJNZ, opJC, opJNC, opJB, opJNB, opJBC, opCJNE, opDJNZR0, opDJNZ, opCJNEA, opCJNER:
			target = positions[n.ordinal]
			mask |= live[target]
			if n.op == opDJNZ || n.op == opCJNER {
				mask |= 1 << n.args[0]
			}
		default:
			mask = liveBefore(n, mask)
		}
		return mask, target
	})
	return live
}

// Register, carry and frame analyses can reuse the edge storage. Only
// indices are retained and every solve discovers its own branch targets.
var liveEdges = sync.Pool{New: func() any { return new([]branchEdge) }}

// solveLive starts with empty sets and solves carry, register and frame
// liveness. Branches preserve every live bit at their destination. After
// the first sweep, only a missing target bit can start new propagation.
// A change can activate earlier or later edges, so repeat to convergence.
func solveLive[T comparable](live []T, missing func(branchEdge) bool, before func(int) (T, int)) {
	buf := liveEdges.Get().(*[]branchEdge)
	edges := (*buf)[:0]
	defer func() { *buf = edges[:0]; liveEdges.Put(buf) }()
	for i := len(live) - 2; i >= 0; i-- {
		v, target := before(i)
		live[i] = v
		if target >= 0 {
			edges = append(edges, branchEdge{from: i, to: target})
		}
	}
	for changed := true; changed; {
		changed = false
		for _, e := range edges {
			if !missing(e) {
				continue
			}
			for i := e.from; i >= 0; i-- {
				v, _ := before(i)
				if v == live[i] {
					break
				}
				live[i] = v
				changed = true
			}
		}
	}
}

// retainNode keeps the current node in an in-place forward compaction.
// Most register sweeps make few changes. Until a deletion opens a gap,
// the node is already in place, including any edits made through a pointer.
func retainNode(out, nodes []node, i int) []node {
	if len(out) == i {
		return nodes[:i+1]
	}
	return append(out, nodes[i])
}
