package mcs51

// Compare a literal against a scalar already captured in registers or RAM.
// Starting with a nonzero literal lane lets all zero lanes use ORL directly.
func equalBytes(a *Asm, x, y, n int, literals []byte) {
	if x >= literalBase {
		x, y = y, x
	}
	first := 0
	zero := func(k int) bool { return y >= literalBase && literals[y-literalBase+k] == 0 }
	for first+1 < n && zero(first) {
		first++
	}
	a.emit(opMOVAD, x+first)
	if !zero(first) {
		a.emit(opXRL, y+first)
	}
	for k := range n {
		if k == first {
			continue
		}
		if zero(k) {
			a.emit(opORL, x+k)
			continue
		}
		a.emit(opMOVDA, 0xf0)
		a.emit(opMOVAD, x+k)
		a.emit(opXRL, y+k)
		a.emit(opORL, 0xf0)
	}
}

// Jump if x < y (less) or x >= y. Flipping the high sign bit gives
// signed operands the same ordering as unsigned ones.
func orderedJump(a *Asm, x, y, n int, signed bool, literals []byte, less bool, end string) {
	if y >= literalBase || x >= literalBase {
		swap := y < literalBase
		if swap {
			x, y = y, x
			less = !less
		}
		var limit uint64
		for k := range n {
			limit |= uint64(literals[y-literalBase+k]) << (8 * k)
		}
		if signed {
			limit ^= 1 << (8*n - 1)
		}
		// A reversed comparison uses y+1 as its first excluded value.
		if swap {
			limit++
		}
		// At full width, MAX+1 wraps to zero. Only a reversed
		// comparison can produce the upper sentinel.
		if limit == 0 || limit == 1<<(8*n) {
			if less == swap {
				a.jump(opJMP, end)
			}
			return
		}
		if signed && limit == 1<<(8*n-1) {
			a.emit(opMOVAD, x+n-1)
			a.emit(opMOVCBIT, 0xe7)
			a.nodes[len(a.nodes)-1].bitTest = true
		} else if !signed && limit == 1 {
			a.emit(opMOVAD, x)
			for k := 1; k < n; k++ {
				a.emit(opORL, x+k)
			}
			if less {
				a.jump(opJZ, end)
			} else {
				a.jump(opJNZ, end)
			}
			return
		} else {
			// Adding the negated limit sets carry exactly when x >= limit.
			// Low zero bytes neither consume nor generate carry.
			op := opADDI
			for k := range n {
				b := int(byte((-limit) >> (8 * k)))
				if b == 0 && op == opADDI {
					continue
				}
				a.emit(opMOVAD, x+k)
				if signed && k == n-1 {
					a.emit(opXRLI, 128)
				}
				a.emit(op, b)
				op = opADDCI
			}
			less = !less
		}
	} else {
		a.emit(opCLR)
		for k := range n {
			if k == n-1 && signed {
				a.emit(opMOVAD, y+k)
				a.emit(opXRLI, 128)
				a.emit(opMOVDA, 0xf0)
				a.emit(opMOVAD, x+k)
				a.emit(opXRLI, 128)
				a.emit(opSUBB, 0xf0)
			} else {
				a.emit(opMOVAD, x+k)
				a.emit(opSUBB, y+k)
			}
		}
	}
	if less {
		a.jump(opJC, end)
	} else {
		a.jump(opJNC, end)
	}
}
