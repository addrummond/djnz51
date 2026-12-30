package mcs51

// Before bank relocation, addresses 0..7 denote the active bank and can use
// register forms, saving one byte per transfer without changing flags.
func shortenRegisters(nodes []node) {
	for j := range nodes {
		shortenRegister(&nodes[j])
	}
}

func shortenRegister(n *node) {
	switch n.op {
	case opADD, opADDC, opSUBB, opANL, opORL, opXRL, opINC, opDEC:
		if n.args[0] < 8 {
			n.op = instructions[n.op].register
		}
	case opMOVDD:
		if n.args[0] < 8 {
			n.op = opMOVRD
		} else if n.args[1] < 8 {
			n.op = opMOVDR
		}
	case opMOVDI:
		if n.args[0] < 8 {
			n.op = opMOVRI
		}
	case opMOVAD:
		if n.args[0] < 8 {
			n.op = opMOVAR
		}
	case opMOVDA:
		if n.args[0] < 8 {
			n.op = opMOVRA
		}
	}
}
