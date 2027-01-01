package mcs51

// Consecutive switch tests compare the same saved value with different
// literals. On the fallthrough edge A still holds value XOR previous.
// XOR with the difference of the literals to form the next comparison.
func chainCases(a *Asm, safe byteSet) {
	targets := a.registerTargets()
	next := func(i int) int {
		for i < len(a.nodes) && a.nodes[i].kind == labelNode && !targets[a.nodes[i].ordinal] {
			i++
		}
		return i
	}
	out := a.nodes[:0]
	prev, mask := -1, 0
	for j := 0; j < len(a.nodes); j++ {
		n := &a.nodes[j]
		if n.kind == labelNode && !targets[n.ordinal] {
			out = retainNode(out, a.nodes, j)
			continue
		}
		if n.op == opMOVAD && n.args[0] < 128 && safe.has(n.args[0]) {
			k := next(j + 1)
			lit := 0
			if k < len(a.nodes) && a.nodes[k].op == opXRLI {
				lit = a.nodes[k].args[0]
				k = next(k + 1)
			}
			if k < len(a.nodes) && a.nodes[k].op == opJZ {
				a.nodes[k].caseTest = true
				addr := n.args[0]
				if prev == addr {
					if lit != mask {
						out = append(out, node{op: opXRLI, args: []int{lit ^ mask}, line: n.line, origin: n.origin})
					}
					for _, m := range a.nodes[j+1 : k] {
						if m.kind == labelNode {
							out = append(out, m)
						}
					}
					out = append(out, a.nodes[k])
				} else {
					out = append(out, a.nodes[j:k+1]...)
				}
				prev, mask = addr, lit
				j = k
				continue
			}
		}
		prev = -1
		out = retainNode(out, a.nodes, j)
	}
	a.nodes = out
}
