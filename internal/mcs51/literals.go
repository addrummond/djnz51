package mcs51

const literalBase = 256

// Literal slots start above the direct address range, so they occupy no
// frame bytes. Rewrite each read before branch relaxation. The assembler
// rejects any remaining out-of-range operand.
func useLiterals(nodes []node, values []byte) {
	if len(values) == 0 {
		return
	}
	for j := range nodes {
		ins := &nodes[j]
		var index int
		switch ins.op {
		case opMOVDD, opMOVRD:
			index = 1
		case opMOVAD, opADD, opADDC, opSUBB, opANL, opORL, opXRL:
		default:
			continue
		}
		k := ins.args[index] - literalBase
		if k < 0 || k >= len(values) {
			continue
		}
		v := int(values[k])
		if index == 0 {
			ins.args = byteOperand(v)
		} else {
			ins.args = []int{ins.args[0], v}
		}
		switch ins.op {
		case opMOVDD:
			ins.op = opMOVDI
		case opMOVRD:
			ins.op = opMOVRI
		case opMOVAD:
			ins.op = opMOVAI
			if v == 0 {
				ins.op = opCLR_A
				ins.args = nil
			}
		default:
			ins.op = instructions[ins.op].immediate
		}
	}
}
