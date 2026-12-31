package mcs51

import "github.com/addrummond/djnz51/internal/ir"

// Temporaries stay in one basic block. R0 and R1 are scratch registers.
// Calls, selected instruction sequences and signed division can clobber
// additional registers, so keep values spanning them in the frame.
func registerLimits(f ir.Func, p plan) []int {
	limits := make([]int, len(f.Code))
	next := len(f.Code)
	for pc := len(f.Code) - 1; pc >= 0; pc-- {
		i := f.Code[pc]
		limits[pc] = next
		_, selected := p.at[pc]
		if selected || i.Op == ir.OpAsm || i.Op == ir.OpAsmOut || i.Op == ir.OpCall || ((i.Op == ir.OpDiv || i.Op == ir.OpMod) && f.Temps[i.X].Signed()) {
			next = pc
			if i.Op != ir.OpCall {
				limits[pc] = pc
			}
		}
	}
	return limits
}

type registerFile [8]int

func (r *registerFile) assign(f ir.Func, pc int, fr *frame, last, sizes []int, reverse bool, demand *demand) int {
	slots := fr.slots
	i := f.Code[pc]
	end, n := last[i.Dst], sizes[i.Dst]
	// A conversion or shift copies x before modifying it. Lane-wise
	// arithmetic consumes both input bytes before writing the result.
	// Reuse a dying input only at its exact base to avoid partial overlap.
	take := func(base, shared int) bool {
		if base < 2 || base+n > 8 {
			return false
		}
		for k := shared; k < n; k++ {
			if r[base+k] > pc {
				return false
			}
		}
		for k := range n {
			r[base+k] = end + 1
		}
		return true
	}
	reuse := func(id int) bool { return last[id] == pc && take(slots[id], sizes[id]) }
	first := 2
	if i.Op == ir.OpCall || f.Code[end].Op == ir.OpRet {
		// Avoid overlapping copies into or out of the ABI return registers.
		first = resultReg(f.Temps[i.Dst])
	} else {
		switch i.Op {
		case ir.OpDiv:
			// After skipping a whole byte the input would only partially
			// overlap the result. A high-to-low rotate can clobber the
			// next source lane, e.g. a 32-bit quotient by 512.
			red := demand.reductions[i.Dst]
			if (red.kind == "signedShift" || red.kind == "shift" && red.k < 8) && reuse(i.X) {
				return slots[i.X]
			}
		case ir.OpMul:
			if n >= 2 && !demand.deferWordArithmetic {
				if src, count := fr.productShift(f, i); count > 0 && reuse(src) {
					return slots[src]
				}
			}
		case ir.OpConv, ir.OpShl, ir.OpShr:
			if reuse(i.X) {
				return slots[i.X]
			}
		case ir.OpAdd, ir.OpSub, ir.OpAnd, ir.OpOr, ir.OpXor:
			if reuse(i.X) {
				return slots[i.X]
			}
			if reuse(i.Y) {
				return slots[i.Y]
			}
		}
	}
	// Probe the other end of the same free range. Keep ABI copies
	// and exact dying-input reuse in their original order.
	if reverse && i.Op != ir.OpCall && f.Code[end].Op != ir.OpRet {
		for start := 8 - n; start >= first; start-- {
			if take(start, 0) {
				return start
			}
		}
		return -1
	}
	for start := first; start+n <= 8; start++ {
		if take(start, 0) {
			return start
		}
	}
	return -1
}
