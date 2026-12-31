package mcs51

// Compare operands already captured in registers or RAM. A mismatch can
// skip later lanes without skipping any source-level volatile reads.
func equalityJump(a *Asm, x, y, n int, literals []byte, equal bool, here, end string) {
	if x >= literalBase {
		x, y = y, x
	}
	test := opJNZ
	if !equal {
		test = opJZ
	}
	// All bits must be set in every lane. Keep this reduction straight
	// line so repeated sentinel checks can share an outlined sequence.
	if n > 1 && y >= literalBase && allOnes(literals[y-literalBase:][:n]) {
		a.emit(opMOVAD, x)
		for k := 1; k < n; k++ {
			a.emit(opANL, x+k)
		}
		a.emit(opCPL_A)
		a.jump(test, end)
		return
	}
	mismatch := end
	if !equal {
		mismatch = here + ".different"
	}
	early := false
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
		a.jump(opJNZ, mismatch)
		early = true
		a.emit(opMOVAD, x+k)
		a.emit(opXRL, y+k)
	}
	a.jump(test, end)
	if early && !equal {
		a.Label(mismatch)
	}
}

func allOnes(lanes []byte) bool {
	for _, b := range lanes {
		if b != 255 {
			return false
		}
	}
	return true
}

// Return the jump for x < y (less) or x >= y, the false edge of the
// source comparison. Flipping the sign bit maps signed to unsigned order.
func orderedTest(a *Asm, x, y, n int, signed bool, literals []byte, less bool) opcode {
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
				return opJMP
			}
			return opNone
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
				return opJZ
			}
			return opJNZ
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
		return opJC
	}
	return opJNC
}

// Store the inverse of the false edge as a zero-or-one C result.
func storeComparison(a *Asm, d int, test opcode) {
	switch test {
	case opJMP, opNone:
		a.emit(opMOVDI, d, int(boolValue(test == opNone)))
		return
	case opJZ, opJNZ:
		// Carry is set exactly when some bit was nonzero.
		a.emit(opADDI, 255)
	}
	if test == opJC || test == opJNZ {
		a.emit(opCPLC)
	}
	a.emit(opCLR_A)
	a.emit(opRLC)
	a.emit(opMOVDA, d)
}
