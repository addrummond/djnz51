package mcs51

import "slices"

// Each immediate zero store saves one byte when A is zero. Pay one
// byte for CLR A only when at least two stores share it. Between them
// allow only instructions that preserve A and ignore its parity. At the
// last store, the old A must be dead on every outgoing path.
func compactZeros(a *Asm, deadA []bool) {
	targets := a.registerTargets()
	var pending []int
	var clears []int
	for j := range a.nodes {
		n := &a.nodes[j]
		if n.kind == labelNode && !targets[n.ordinal] {
			continue
		}
		switch n.op {
		case opMOVRI, opMOVDI, opMOVAtR0I:
			if n.op == opMOVDI && n.args[0] >= 128 {
				break // Leave peripherals alone.
			}
			if n.args[len(n.args)-1] == 0 {
				pending = append(pending, j)
			}
			continue
		case opMOVDD, opMOVRD, opMOVDR, opMOVAtR0D, opMOVDAtR0:
			if n.args[0] < 128 && n.args[len(n.args)-1] < 128 {
				continue
			}
		case opINCR, opDECR, opCLR:
			continue
		}
		if len(pending) >= 2 && deadA[pending[len(pending)-1]] {
			clears = append(clears, pending[0])
			for _, i := range pending {
				v := &a.nodes[i]
				switch v.op {
				case opMOVDI:
					v.op, v.args = opMOVDA, v.args[:1]
				case opMOVRI:
					v.op, v.args = opMOVRA, v.args[:1]
				case opMOVAtR0I:
					v.op, v.args = opMOVAtR0A, nil
				}
			}
		}
		pending = pending[:0]
	}
	// Only the clears need additional space. Expand backwards so each
	// store and the intervening source labels move at most once.
	end := len(a.nodes)
	a.nodes = slices.Grow(a.nodes, len(clears))[:end+len(clears)]
	for k := len(clears) - 1; k >= 0; k-- {
		i := clears[k]
		n := a.nodes[i]
		copy(a.nodes[i+k+1:], a.nodes[i:end])
		a.nodes[i+k] = node{op: opCLR_A, line: n.line, origin: n.origin}
		end = i
	}
}
