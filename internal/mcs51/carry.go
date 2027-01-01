package mcs51

import "math/bits"

type carryEffect uint8

const (
	unknownCarry carryEffect = iota
	keepCarry
	defineCarry
	readCarry
	branchCarry
	barrierCarry
)

// At this stage calls still follow the C ABI, where carry is scratch.
// peepholeAllowed excludes explicit PSW accesses and raw displacements.
func carryBehavior(op opcode) carryEffect { return instructions[op].carry }

// Carry is observable past the end of a fragment or at an unresolved
// destination. Carry-preserving branches propagate all successor uses,
// so the same sparse solver works for this single bit.
func carryLive(nodes []node, lookup func(*node) (int, bool)) []bool {
	live := make([]bool, len(nodes)+1)
	live[len(nodes)] = true
	solveLive(live, func(e branchEdge) bool { return live[e.to] && !live[e.from] }, func(j int) (bool, int) {
		n := &nodes[j]
		v := live[j+1]
		if n.kind == labelNode || n.preservesRegisters {
			return v, -1
		}
		switch carryBehavior(n.op) {
		case keepCarry:
			return v, -1
		case defineCarry:
			return false, -1
		case branchCarry:
			dst, ok := lookup(n)
			if !ok {
				return true, -1
			}
			return live[dst] || (v && n.op != opJMP && n.op != opLJMP && n.op != opSJMP), dst
		default:
			return true, -1
		}
	})
	return live
}

// A zero addend can trade places with the source. For 0xff only the
// carry agrees: x + 255 + C overflows exactly when 0 - x - C borrows.
// A zero source in that case simply propagates carry.
func shortenCarryLoads(a *Asm, live []byteSet, drop []bool) {
	for j := range a.nodes {
		n := &a.nodes[j]
		if n.op != opADDCI || drop[j] {
			continue
		}
		subtract := n.args[0] == 255 && !live[j+1].has(acc)
		if !subtract && n.args[0] != 0 {
			continue
		}
		i := j - 1
		for i >= 0 && a.nodes[i].marker {
			i--
		}
		if i < 0 || drop[i] {
			continue
		}
		load := &a.nodes[i]
		if subtract && load.op == opCLR_A {
			drop[i], drop[j] = true, true
			continue
		}
		// Keep peripheral reads in place. B is an ordinary arithmetic operand.
		if load.op != opMOVAR && (load.op != opMOVAD || load.args[0] >= 128 && load.args[0] != 0xf0) {
			continue
		}
		op := opADDC
		if subtract {
			op = opSUBB
		}
		if load.op == opMOVAR {
			op = instructions[op].register
		}
		a.nodes[j].op, a.nodes[j].args = op, load.args
		a.nodes[j].carryLoad = true
		load.op, load.args = opCLR_A, nil
	}
}

// Select comparisons after copy reuse. A zero on an equality edge can
// feed a later store, so neither successor may need A for CJNE. Testing
// against one by decrementing still produces zero on the equal edge.
func shortenTests(a *Asm, live []byteSet, drop []bool) {
	var carry []bool
	lookup := func(n *node) (int, bool) {
		i := a.refs.positions[n.ordinal]
		return i, n.ordinal != 0 && a.nodes[i].kind == labelNode && a.nodes[i].ordinal == n.ordinal
	}
	for j := range a.nodes {
		n := &a.nodes[j]
		if j == 0 || (n.op != opJNZ && n.op != opJZ) || n.caseTest {
			continue
		}
		i := j - 1
		for i >= 0 && a.nodes[i].marker {
			i--
		}
		if i < 0 || drop[i] {
			continue
		}
		x := &a.nodes[i]
		if x.op != opANLI && (i != j-1 || x.op != opXRLI) {
			continue
		}
		dst, ok := lookup(n)
		if !ok {
			continue
		}
		fall, taken := live[j+1].has(acc), live[dst].has(acc)
		if x.op == opANLI {
			// JB and JNB leave A unmasked on both edges and preserve carry.
			mask := byte(x.args[0])
			if !fall && !taken && bits.OnesCount8(mask) == 1 {
				if n.op == opJZ {
					n.op = opJNB
				} else {
					n.op = opJB
				}
				n.args = []int{acc + bits.TrailingZeros8(mask)}
				if a.multi {
					n.mergeSources(*x)
				}
				drop[i] = true
			}
			continue
		}
		if n.op == opJNZ && taken || n.op == opJZ && fall {
			continue
		}
		if x.args[0] == 1 {
			x.op, x.args = opDECA, nil
			continue
		}
		if n.op != opJNZ || fall || x.args[0] == 255 {
			continue
		}
		if carry == nil {
			carry = carryLive(a.nodes, lookup)
		}
		if carry[j] {
			continue
		}
		n.op, n.args = opCJNEA, x.args
		if a.multi {
			n.mergeSources(*x)
		}
		drop[j-1] = true
		if j >= 2 && a.nodes[j-2].op == opMOVAR && !drop[j-2] {
			load := a.nodes[j-2]
			n.op, n.args = opCJNER, []int{load.args[0], x.args[0]}
			if a.multi {
				n.mergeSources(load)
			}
			drop[j-2] = true
		}
	}
}

// A bit selecting between zero and a byte constant needs no branch.
// SUBB A,ACC computes A-A-C, turning carry into an all-ones mask.
// Only collapse a closed diamond with one entry and a dead A at the join.
func maskBitChoices(a *Asm, live []byteSet, drop []bool) {
	var refs []int
	for j := range a.nodes {
		test := &a.nodes[j]
		if !test.bitTest || test.op != opMOVCBIT || j+1 >= len(a.nodes) {
			continue
		}
		branch := a.nodes[j+1]
		if branch.op != opJC && branch.op != opJNC {
			continue
		}
		if refs == nil {
			refs = resizeScratch(&a.refs.next, len(a.refs.positions))
			clear(refs)
			for i := range a.nodes {
				n := &a.nodes[i]
				if n.kind == instructionNode && n.label != "" {
					refs[n.ordinal]++
				}
			}
		}
		next := func(i int, allow uint32) int {
			for i < len(a.nodes) && a.nodes[i].kind == labelNode {
				id := a.nodes[i].ordinal
				if refs[id] > 0 && id != allow {
					return len(a.nodes)
				}
				i++
			}
			return i
		}
		x := next(j+2, 0)
		if x >= len(a.nodes) || a.nodes[x].op != opMOVRI || drop[x] {
			continue
		}
		jump := next(x+1, 0)
		if jump >= len(a.nodes) || a.nodes[jump].op != opJMP {
			continue
		}
		y := next(jump+1, branch.ordinal)
		taken := a.refs.positions[branch.ordinal]
		if y >= len(a.nodes) || a.nodes[y].op != opMOVRI || drop[y] || refs[branch.ordinal] != 1 || taken <= jump || taken >= y {
			continue
		}
		join := a.refs.positions[a.nodes[jump].ordinal]
		if join <= y || live[y+1].has(acc) {
			continue
		}
		ok := true
		for k := y + 1; k < join; k++ {
			if a.nodes[k].kind != labelNode {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		l, r := a.nodes[x].args, a.nodes[y].args
		if l[0] != r[0] || (l[1] == 0) == (r[1] == 0) {
			continue
		}
		if a.multi {
			for _, k := range []int{j + 1, x, jump, y} {
				a.nodes[j].mergeSources(a.nodes[k])
			}
		}
		if (branch.op == opJC) == (r[1] == 0) {
			a.nodes[j+1].op, a.nodes[j+1].label = opCPLC, ""
		} else {
			drop[j+1] = true
		}
		a.nodes[jump].label, a.nodes[jump].ordinal = "", 0
		switch mask := l[1] | r[1]; mask {
		case 255:
			// A - A - C already supplies the complete mask.
			a.nodes[x].op, a.nodes[x].args = opSUBB, []int{acc}
			a.nodes[x].shiftMask = 255
			drop[jump] = true
		case 1, 128:
			// Rotate carry directly into the requested end of a zero byte.
			a.nodes[x].op, a.nodes[x].args = opCLR_A, nil
			a.nodes[jump].op, a.nodes[jump].args = opRLC, nil
			if mask == 128 {
				a.nodes[jump].op = opRRC
			}
		default:
			a.nodes[x].op, a.nodes[x].args = opSUBB, []int{acc}
			a.nodes[jump].op, a.nodes[jump].args = opANLI, []int{mask}
		}
		a.nodes[y].op, a.nodes[y].args = opMOVRA, []int{l[0]}
	}
}

// SUBB A,ACC preserves carry and fills A with copies of it. A sign
// test can consume carry directly. Rotating that mask through the
// same carry also preserves both values.
func reuseBorrow(a *Asm, live []byteSet, drop []bool) {
	for j := range a.nodes {
		n := &a.nodes[j]
		if n.op != opMOVCBIT || n.args[0] != acc+7 || drop[j] {
			continue
		}
		i := j - 1
		for i >= 0 && (a.nodes[i].marker || drop[i] || a.nodes[i].op == opMOVRI) {
			i--
		}
		if i < 0 {
			continue
		}
		mask := a.nodes[i]
		// Register promotion can encode the same subtraction against
		// a register holding the accumulator's current value.
		if !(mask.op == opSUBB && mask.args[0] == acc || mask.op == opSUBBR && mask.shiftMask == 255) {
			continue
		}
		drop[j] = true
		if j+1 < len(a.nodes) && a.nodes[j+1].op == opRRC {
			drop[j+1] = true
		}
		if !live[j+1].has(acc) {
			drop[i] = true
		}
	}
}

// JC falls through with CY clear. CJNE falls through on equality,
// which also clears CY. Only untargeted source markers may intervene.
func removeFallthroughClears(a *Asm, targets map[string]bool) bool {
	out := a.nodes[:0]
	prev := -1
	for _, n := range a.nodes {
		if n.op == opCLR && prev >= 0 {
			switch out[prev].op {
			case opJC, opCJNE, opCJNEA, opCJNER:
				if a.multi {
					out[prev].mergeSources(n)
				}
				continue
			}
		}
		if !n.marker || targets[n.label] {
			prev = len(out)
		}
		out = append(out, n)
	}
	changed := len(out) != len(a.nodes)
	a.nodes = out
	return changed
}
