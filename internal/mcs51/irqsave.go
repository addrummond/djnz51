package mcs51

import (
	"fmt"
	"slices"
)

// Follow both branch successors and the complete call graph after register
// allocation and ABI selection. Outlining preserves these writes. Dense
// switch tables selected during placement can additionally write DPTR.
func interruptWrites(nodes []node, labels map[string]int, handler string) byteSet {
	var writes byteSet
	writes.include(0xd0)
	writes.include(acc)
	all := byteSet{}
	for _, r := range savedRegisters {
		all.include(r)
	}
	start, ok := labels[handler]
	if !ok {
		return all
	}
	seen := make([]bool, len(nodes))
	work := []int{start}
	for len(work) > 0 {
		i := work[len(work)-1]
		work = work[:len(work)-1]
		for ; i < len(nodes) && !seen[i]; i++ {
			seen[i] = true
			n := nodes[i]
			if n.kind == labelNode {
				continue
			}
			if n.op == opJZ && n.caseTest {
				writes.include(0x82)
				writes.include(0x83)
			}
			switch n.op {
			case opINLINE:
				writes = writes.union(n.inline().touched)
			case opRET, opRETI:
				goto done
			case opLCALL, opCALL, opJMP, opLJMP, opSJMP, opJZ, opJNZ, opJC, opJNC, opJB, opJNB, opCJNE, opDJNZR0, opDJNZ, opCJNEA, opCJNER:
				if n.op == opDJNZ {
					writes.include(n.args[0])
				} else if n.op == opDJNZR0 {
					writes.include(0)
				}
				// Even a branch to the common restore can have a
				// live fallthrough when a condition has been inverted.
				if n.label != "@irq.return" {
					dst, ok := labels[n.label]
					if !ok {
						return all
					}
					work = append(work, dst)
				}
				if n.op == opJMP || n.op == opLJMP || n.op == opSJMP {
					goto done
				}
			case opMOVDD, opMOVDR, opMOVRD, opMOVDI, opMOVDA, opMOVRA, opMOVRI, opMOVDAtR0, opINC, opDEC, opINCR, opDECR, opANLDI, opORLDI, opXRLDI:
				writes.include(n.args[0])
			case opMOVBITC, opSETBIT, opCPLBIT, opCLRBIT:
				if b := n.args[0]; b >= 128 {
					writes.include(b & 0xf8)
				}
			case opMOVDPTR, opINCDPTR:
				writes.include(0x82)
				writes.include(0x83)
			case opMOVR0A:
				writes.include(0)
			case opMOVR6A, opXCHR6:
				writes.include(6)
			case opDIVAB, opMULAB:
				writes.include(0xf0)
			case opPUSH, opMOVAR, opMOVAD, opMOVAI, opMOVCBIT, opMOVAAtR0, opMOVXAAtDPTR, opMOVXAtDPTRA, opMOVXAtR0A, opMOVAtR0A, opMOVAtR0D, opMOVAtR1D, opMOVAtR0I, opMOVC,
				opNOP, opCLR_A, opCPL_A, opCLR, opCPLC, opINCA, opDECA, opRL_A, opRR_A, opSWAP_A, opRRC, opRLC, opADD, opADDC, opSUBB, opANL, opORL, opXRL, opADDR, opADDCR, opSUBBR, opANLR, opORLR, opXRLR, opADDI, opADDCI, opSUBBI, opANLI, opORLI, opXRLI:
				// Only A, flags or pointed-to memory can change.
			default:
				return all
			}
		}
	done:
	}
	return writes
}

// Firmware handlers share a single RETI. Put commonly saved registers
// first so smaller save sets can enter the matching suffix of the POPs.
// Non-nested sets round up to a safe prefix. Ordinary wrappers have their
// own return sequences and can use the exact set independently.
func trimInterruptSaves(a *Asm, irqs []Interrupt) bool {
	if len(irqs) == 0 {
		return true
	}
	labels := borrowLabels()
	defer releaseLabels(labels)
	for i, n := range a.nodes {
		if n.kind == labelNode {
			labels[n.label] = i
		}
	}
	masks := make([]byteSet, len(irqs))
	var freq [256]int
	banks := bankPlan{}
	for i, irq := range irqs {
		banks[irq.Priority] = irq.Bank
		masks[i] = interruptWrites(a.nodes, labels, irq.Handler)
		if irq.Bank != 0 {
			masks[i][0] &^= 0xff
		}
		for _, r := range savedRegisters {
			if masks[i].has(r) {
				freq[r]++
			}
		}
	}
	order := savedRegisters
	slices.SortStableFunc(order[:], func(x, y int) int {
		// Banked handlers must never need a bank-zero save to enter a
		// shared POP suffix. Keep all working registers after the SFRs.
		if banks.count() > 1 && (x < 8) != (y < 8) {
			return y - x
		}
		return freq[y] - freq[x]
	})
	var common []int
	for _, r := range order {
		if freq[r] > 0 {
			common = append(common, r)
		}
	}
	sets := map[string][]int{}
	entries := map[string]Interrupt{}
	exits := map[int]string{len(common): "@irq.return"}
	for i, irq := range irqs {
		var saved []int
		entry := irq.Handler
		if irq.FirmwareManaged {
			for j, r := range common {
				if masks[i].has(r) {
					saved = common[:j+1]
				}
			}
			if len(saved) < len(common) {
				exits[len(saved)] = fmt.Sprintf("@irq.return.%d", len(saved))
			}
		} else {
			entry = "@irq." + entry
			for _, r := range savedRegisters {
				if masks[i].has(r) {
					saved = append(saved, r)
				}
			}
		}
		sets[entry] = saved
		entries[entry] = irq
	}
	out := Asm{nodes: a.takeBuffer(len(a.nodes))}
	var saved []int
	var current Interrupt
	for i := 0; i < len(a.nodes); i++ {
		n := a.nodes[i]
		if n.kind == labelNode {
			if s, ok := sets[n.label]; ok {
				saved = s
				current = entries[n.label]
			}
			if n.label == "@irq.return" {
				saved = common
			}
		}
		// Only rewrite complete wrapper sequences.
		if n.op == opPUSH || n.op == opPOP {
			if len(saved) == 0 || i+len(savedRegisters) > len(a.nodes) {
				return false
			}
			for k, r := range savedRegisters {
				if n.op == opPOP {
					r = savedRegisters[len(savedRegisters)-1-k]
				}
				part := a.nodes[i+k]
				if part.op != n.op || part.args[0] != r {
					return false
				}
			}
		}
		switch n.op {
		case opPUSH:
			for _, r := range saved {
				out.emit(opPUSH, r)
			}
			// Entry can interrupt a lower level between its bank-select
			// instructions. Every bit set by any lower level is potentially live.
			incoming := a.foregroundBanks
			for level, bank := range banks {
				if level < current.Priority {
					incoming |= bank
				}
			}
			for bit := range 2 {
				if current.Bank&(1<<bit) != 0 {
					out.emit(opSETBIT, 0xd3+bit)
				} else if incoming&(1<<bit) != 0 {
					out.emit(opCLRBIT, 0xd3+bit)
				}
			}
			i += len(savedRegisters) - 1
		case opPOP:
			for j := len(saved); j > 0; j-- {
				if irqs[0].FirmwareManaged && j < len(saved) && exits[j] != "" {
					out.Label(exits[j])
				}
				out.emit(opPOP, saved[j-1])
			}
			i += len(savedRegisters) - 1
		default:
			if n.kind == instructionNode && n.label == "@irq.return" {
				n.label = exits[len(saved)]
			}
			out.nodes = append(out.nodes, n)
		}
	}
	a.replaceNodes(out.nodes)
	return true
}
