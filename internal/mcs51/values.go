package mcs51

// Direct RAM, A, DPL and DPH. A free snapshot stores its successor in slot zero.
type valueState [128 + 3]int32

// Number scalar values through forward branches. Literal bytes use 0..255;
// other values receive a fresh number on each definition. A private byte
// can have several copies. Prefer the cheapest encoding at each read.
func reuseCopies(a *Asm, safe byteSet) {
	// A back edge or call target starts a new value numbering region.
	// Forward edges retain only facts common to all predecessors.
	// Each node can reset or merge a full state and issue a fresh
	// value. Skip optional forwarding before an identifier could wrap.
	if len(a.nodes) > (1<<31-512)/513 {
		return
	}
	// Only internal RAM, A and DPTR carry reusable values. Keep branch
	// snapshots compact and reserve a contiguous range of IDs on reset.
	const aSlot, lo, hi = 128, 129, 130
	refs := a.registerIndex()
	refs.refresh(a.nodes)
	barrier := resizeScratch(&refs.entry, len(refs.positions))
	clear(barrier)
	barrier[0] = true // Explicit displacements have no symbolic join.
	for j := range a.nodes {
		n := &a.nodes[j]
		if n.kind != instructionNode || n.label == "" {
			continue
		}
		switch n.op {
		case opJB, opJNB, opJC, opJNC, opCJNE, opJZ, opJNZ, opJMP, opSJMP, opLJMP, opDJNZR0, opDJNZ:
			if refs.positions[n.ordinal] > j {
				continue
			}
		}
		// A destination with an unmodeled incoming edge cannot inherit
		// facts from just the modeled predecessors.
		barrier[n.ordinal] = true
	}
	incoming := resizeScratch(&refs.next, len(barrier))
	clear(incoming)
	// A forward join owns its snapshot only until its label is consumed.
	// One-based indices keep the snapshot pool pointer-free.
	states := refs.states[:0]
	free := 0
	defer func() { refs.states = states[:0] }()
	next := int32(256)
	freshID := func() int32 { next++; return next }
	var values valueState
	reset := func() {
		for k := range values {
			values[k] = next + 1 + int32(k)
		}
		next += int32(len(values))
	}
	merge := func(dst *valueState, src *valueState) {
		for k, v := range dst {
			if v != src[k] {
				dst[k] = freshID()
			}
		}
	}
	reset()
	fall := true
	// Remember the last partial byte built by rotating bits into zero.
	// A value ID follows copies through registers and forward edges.
	var partial int32
	var used int
	clearCarry := false
	out := a.nodes[:0]
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.kind != instructionNode {
			if n.kind != labelNode || n.ordinal != 0 {
				clearCarry = false
			}
			if n.kind != labelNode || n.ordinal != 0 && barrier[n.ordinal] {
				reset()
			} else if id := incoming[n.ordinal]; id != 0 {
				v := &states[id-1]
				if fall {
					merge(&values, v)
				} else {
					values = *v
				}
				incoming[n.ordinal] = 0
				v[0] = int32(free)
				free = id
			} else if !fall {
				reset()
			}
			fall = true
			out = retainNode(out, a.nodes, i)
			continue
		}
		fall = true
		fresh := freshID()
		transfer := func(dst int, id int32) bool {
			slot := dst
			if dst == acc {
				slot = aSlot
			}
			if safe.has(dst) && values[slot] == id {
				return true
			}
			if dst != acc && values[aSlot] == id && n.width() > 1 {
				if dst < 8 || n.width() > 2 {
					n.op, n.args = opMOVDA, []int{dst}
					shortenRegister(n)
				}
			} else if dst == acc && id == 0 {
				n.op, n.args = opCLR_A, nil
			} else if n.width() > 1 {
				for r := range 8 {
					if values[r] != id {
						continue
					}
					if dst == acc {
						n.op, n.args = opMOVAR, []int{r}
					} else if n.width() > 2 {
						n.op, n.args = opMOVDR, []int{dst, r}
					}
					break
				}
			}
			if safe.has(dst) {
				values[slot] = id
			}
			return false
		}
		source := func(src int) int32 {
			if src < 128 && safe.has(src) {
				return values[src]
			}
			return fresh
		}
		drop := false
		if clearCarry {
			switch n.op {
			case opMOVAR, opMOVRA, opCLR_A, opMOVAD, opRLC:
			case opMOVDA:
				clearCarry = n.args[0] < 128
			default:
				clearCarry = false
			}
		}
		switch n.op {
		case opMOVDD, opMOVDR, opMOVRD:
			if n.args[0] >= 128 {
				reset()
			} else {
				drop = transfer(n.args[0], source(n.args[1]))
			}
		case opMOVDA, opMOVRA:
			if n.args[0] >= 128 {
				reset()
			} else {
				drop = transfer(n.args[0], values[aSlot])
			}
		case opMOVAR, opMOVAD:
			drop = transfer(acc, source(n.args[0]))
		case opMOVDI, opMOVRI:
			if n.args[0] >= 128 {
				reset()
			} else {
				drop = transfer(n.args[0], int32(n.args[1]))
			}
		case opCLR_A:
			drop = transfer(acc, 0)
		case opMOVAI:
			drop = transfer(acc, int32(n.args[0]))
		case opMOVR6A:
			drop = transfer(6, values[aSlot])
		case opMOVR0A:
			drop = transfer(0, values[aSlot])
		case opADD, opADDC, opSUBB, opANL, opORL, opXRL:
			id := source(n.args[0])
			for r := range 8 {
				if values[r] == id {
					n.op, n.args = instructions[n.op].register, []int{r}
					break
				}
			}
			values[aSlot] = fresh
		case opADDR, opADDCR, opSUBBR, opANLR, opORLR, opXRLR, opADDI, opADDCI, opSUBBI, opANLI, opORLI, opXRLI, opINCA, opDECA, opRL_A, opRR_A, opSWAP_A, opRRC, opDIVAB, opMULAB, opMOVC, opMOVAAtR0, opMOVXAAtDPTR:
			values[aSlot] = fresh
		case opRLC:
			id := values[aSlot]
			if id == 0 && clearCarry {
				// Rotating zero through a clear carry preserves both.
				drop = true
				break
			}
			width := 8
			if id == 0 {
				width = 0
			} else if id == partial {
				width = used
			}
			clearCarry = width < 8
			if width < 7 {
				partial, used = fresh, width+1
			}
			values[aSlot] = fresh
		case opINC, opDEC, opINCR, opDECR:
			if n.args[0] >= 128 {
				reset()
			} else {
				values[n.args[0]] = fresh
			}
		case opJB, opJNB, opJC, opJNC, opCJNE, opJZ, opJNZ, opJMP, opSJMP, opLJMP, opDJNZR0, opDJNZ:
			if n.op == opDJNZ {
				if n.args[0] < 128 {
					values[n.args[0]] = fresh
				} else {
					reset()
				}
			} else if n.op == opDJNZR0 {
				values[0] = fresh
			}
			if !barrier[n.ordinal] {
				// Only the taken edge of JZ establishes a zero accumulator.
				saved := values[aSlot]
				if n.op == opJZ {
					values[aSlot] = 0
				}
				if id := incoming[n.ordinal]; id != 0 {
					merge(&states[id-1], &values)
				} else if free != 0 {
					incoming[n.ordinal] = free
					v := &states[free-1]
					free = int(v[0])
					*v = values
				} else {
					states = append(states, values)
					incoming[n.ordinal] = len(states)
				}
				values[aSlot] = saved
			}
			switch n.op {
			case opJNZ:
				values[aSlot] = 0
			case opDJNZR0:
				values[0] = 0
			case opJMP, opSJMP, opLJMP:
				fall = false
				reset()
			}
		case opXCHR6:
			values[aSlot], values[6] = values[6], values[aSlot]
		case opRET:
			// In a local speed trial, forward facts around a returning
			// path. Keeping the join conservative in size trials gives
			// the outliner more identical sequences to share.
			fall = !n.localCode
			reset()
		case opMOVDPTR, opINCDPTR:
			// DPL and DPH are outside the scalar forwarding set. Use
			// their literal values to track DPTR through forward joins.
			if !a.extended {
				break
			}
			known := values[lo] < 256 && values[hi] < 256
			addr := int(values[hi])<<8 | int(values[lo])
			if n.op == opINCDPTR {
				if !known {
					values[lo], values[hi] = fresh, fresh
					break
				}
				addr = (addr + 1) & 0xffff
			} else {
				if n.label != "" || len(n.args) != 1 || uint(n.args[0]) > 65535 {
					values[lo], values[hi] = fresh, fresh
					break
				}
				next := n.args[0]
				if known && addr+1 == next {
					n.op, n.args = opINCDPTR, nil
				}
				addr = next
			}
			values[lo], values[hi] = int32(addr&255), int32(addr>>8)
		case opMOVCBIT, opCPLC, opCLR, opNOP:
		default:
			reset()
		}
		if !drop {
			out = retainNode(out, a.nodes, i)
		}
	}
	a.nodes = out
}
