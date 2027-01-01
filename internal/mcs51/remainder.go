package mcs51

import (
	"math/bits"

	"github.com/addrummond/djnz51/internal/ir"
)

type reduction struct {
	kind string
	k    uint64
}

// Choose a division sequence using mathematical bounds. The unsigned
// bit-pattern bound excludes negative inputs only below the sign bit.
func (d *demand) reduce(f ir.Func, i ir.Inst, defs []int, values []interval) {
	t := f.Temps[i.X]
	x, y := d.max[i.X], d.max[i.Y]
	if t.Signed() && y > fullBound(t)/2 {
		return
	}
	var r reduction
	// A conversion of a nonnegative literal may truncate it. Only
	// follow conversions that leave its bit pattern unchanged.
	id := i.Y
	for f.Code[defs[id]].Op == ir.OpConv {
		src := f.Code[defs[id]].X
		if d.max[src] != y || f.Temps[src].Signed() && y > fullBound(f.Temps[src])/2 {
			break
		}
		id = src
	}
	literal := f.Code[defs[id]].Op == ir.OpConst
	negative := t.Signed() && x > fullBound(t)/2
	power := literal && y > 1 && y&(y-1) == 0
	if negative && !power {
		if t != ir.Int || !values[i.X].fits(interval{-255, 255}) || !d.octet[i.Y] {
			return
		}
		r.kind = "byteMagnitude"
	} else if power && (negative || i.Op == ir.OpDiv && !d.bytePair(i)) {
		if d.deferWordArithmetic {
			d.deferred = true
		} else {
			r = reduction{"shift", uint64(bits.TrailingZeros64(uint64(y)))}
			if i.Op == ir.OpMod {
				r.kind = "signedMask"
			} else if negative {
				r.kind = "signedShift"
			}
		}
	} else if i.Op == ir.OpMod {
		var lo bound
		if v := values[i.Y]; v.lo > 0 && v.lo <= v.hi {
			lo = bound(v.lo)
		}
		if literal {
			lo = y
			if y != 0 && y&(y-1) == 0 {
				r = reduction{"mask", uint64(y - 1)}
			} else if x == y && y <= 255 && y != 0 {
				r = reduction{"wrap", uint64(y)}
			}
		}
		if r.kind == "" && lo > 0 {
			switch {
			case x < lo:
				r.kind = "copy"
			case x/2 < lo && !d.bytePair(i):
				// At most one subtraction. Ordinary byte pairs already
				// have DIV AB, which is smaller than subtract and restore.
				r.kind = "subtract"
			}
		}
	}
	if r.kind == "" && i.Op == ir.OpMod && x == 256 && values[i.X].lo > 0 && values[i.X].hi == 256 && y <= 256 {
		r.kind = "increment"
	}
	if r.kind == "" && x <= 255 && y == 256 {
		r.kind = "guard"
	}
	if r.kind != "" {
		if d.reductions == nil {
			d.reductions = make(map[int]reduction)
		}
		d.reductions[i.Dst] = r
	}
}

// Only shifts can reuse the dividend's registers. Only the low w result
// bytes are live, but the borrow test must include every input lane.
func (r reduction) emit(a *Asm, op ir.Operation, here string, dst, x, y, n, w, immediate int) {
	done := here + ".reduced"
	switch r.kind {
	case "byteMagnitude":
		// A difference of two bytes has high byte 00 or FF. Its
		// magnitude fits DIV AB even when its signed value exceeds
		// the signed byte range. Quotient and remainder both inherit
		// the dividend sign for a positive divisor.
		if immediate != 0 {
			a.emit(opMOVDI, 0xf0, immediate)
		} else {
			a.emit(opMOVDD, 0xf0, y)
		}
		divide := func() {
			a.emit(opDIVAB)
			if op == ir.OpMod {
				a.emit(opMOVAD, 0xf0)
			}
		}
		a.emit(opMOVAD, x+1)
		a.jump(opJNZ, here+".negative")
		a.emit(opMOVAD, x)
		divide()
		if w > 1 {
			a.emit(opMOVDI, dst+1, 0)
			a.emit(opMOVDA, dst)
		}
		a.jump(opJMP, done)
		a.Label(here + ".negative")
		a.emit(opMOVAD, x)
		a.emit(opCPL_A)
		a.emit(opINCA)
		divide()
		if w > 1 {
			// DIV clears carry. Negate the magnitude and extend the
			// borrow, leaving the high byte zero for a zero result.
			a.emit(opMOVDA, dst)
			a.emit(opCLR_A)
			a.emit(opSUBB, dst)
			a.emit(opMOVDA, dst)
			a.emit(opSUBB, acc)
			a.emit(opMOVDA, dst+1)
			a.Label(done)
			return
		}
		a.emit(opCPL_A)
		a.emit(opINCA)
		a.Label(done)
		a.emit(opMOVDA, dst)
		return
	case "signedMask":
		// Start with the low k bits. Subtract 2^k for a negative
		// dividend only when the low bits are nonzero. This is just
		// setting every bit above the mask, including in a partial byte.
		whole := int(r.k / 8)
		for j := range min(whole, w) {
			a.emit(opMOVDD, dst+j, x+j)
		}
		if w <= whole {
			return
		}
		mask := 1<<(r.k%8) - 1
		start := 0
		if mask != 0 {
			a.emit(opMOVAD, x+whole)
			a.emit(opANLI, mask)
			a.emit(opMOVDA, dst+whole)
		} else {
			a.emit(opMOVAD, x)
			start = 1
		}
		for j := start; j < whole; j++ {
			a.emit(opORL, x+j)
		}
		a.jump(opJZ, done)
		a.emit(opMOVAD, x+n-1)
		signMask(a)
		a.Label(done)
		for j := whole + 1; j < w; j++ {
			a.emit(opMOVDA, dst+j)
		}
		if mask != 0 {
			a.emit(opANLI, 255-mask)
			a.emit(opORL, dst+whole)
		}
		a.emit(opMOVDA, dst+whole)
		return
	case "signedShift":
		// Arithmetic shifts round down. For negative x, adding 2^k-1
		// before shifting rounds toward zero, even for signed minima.
		a.emit(opMOVAD, x+n-1)
		bias := uint64(1)<<r.k - 1
		add := opADD
		if bias == 1 {
			// For halving, the sign in carry is already the bias.
			a.emit(opRLC)
			bias, add = 0, opADDC
		} else {
			signMask(a)
			if r.k > 8 {
				a.emit(opMOVRA, 1)
			}
		}
		for j := range n {
			mask := int(byte(bias >> (8 * j)))
			if mask == 0 {
				a.emit(opCLR_A)
			} else {
				if j != 0 {
					a.emit(opMOVAR, 1)
				}
				if mask != 255 {
					a.emit(opANLI, mask)
				}
			}
			a.emit(add, x+j)
			add = opADDC
			a.emit(opMOVDA, dst+j)
		}
		emitShift(a, here, ir.OpShr, dst, dst, -1, n, w, int(r.k), true, false)
		return
	case "shift":
		shiftRightConstant(a, here, dst, x, n, w, int(r.k))
		return
	case "mask", "copy":
		for j := range w {
			mask := byte(r.k >> (8 * j))
			switch {
			case r.kind == "copy" || mask == 255:
				a.emit(opMOVDD, dst+j, x+j)
			case mask == 0:
				a.emit(opMOVDI, dst+j, 0)
			default:
				a.emit(opMOVAD, x+j)
				a.emit(opANLI, int(mask))
				a.emit(opMOVDA, dst+j)
			}
		}
		return
	case "subtract":
		a.emit(opCLR)
		for j := range n {
			a.emit(opMOVAD, x+j)
			if immediate != 0 {
				a.emit(opSUBBI, int(byte(immediate>>(8*j))))
			} else {
				a.emit(opSUBB, y+j)
			}
			if j < w {
				a.emit(opMOVDA, dst+j)
			}
		}
		a.jump(opJNC, done)
		for j := range w {
			a.emit(opMOVDD, dst+j, x+j)
		}
		a.Label(done)
		return
	case "wrap":
		a.emit(opMOVAD, x)
		a.jump(opCJNE, done, int(r.k))
		a.emit(opCLR_A)
		a.Label(done)
		a.emit(opMOVDA, dst)
	case "increment":
		// A promoted byte increment is in 1..256. Subtract one in
		// byte arithmetic, then use ((x-1)%y + 1)%y. For y==256
		// the low byte of x is already the answer.
		if immediate != 0 {
			a.emit(opMOVDI, 0xf0, immediate)
		} else {
			a.emit(opMOVDD, dst, x)
			a.emit(opMOVAD, y)
			a.jump(opJZ, done)
			a.emit(opMOVDA, 0xf0)
		}
		a.emit(opMOVAD, x)
		a.emit(opDECA)
		a.emit(opDIVAB)
		a.emit(opMOVAD, 0xf0)
		a.emit(opINCA)
		if immediate != 0 {
			a.emit(opMOVDI, 0xf0, immediate)
		} else {
			a.emit(opMOVDD, 0xf0, y)
		}
		a.emit(opDIVAB)
		a.emit(opMOVDD, dst, 0xf0)
		a.Label(done)
	case "guard":
		// 256 is the only defined divisor whose low byte is zero.
		// For a byte dividend the quotient is zero and the remainder
		// is the original dividend.
		a.emit(opMOVAD, y)
		if op == ir.OpMod {
			guardedRemainder(a, done, dst, x)
		} else {
			a.jump(opJZ, done)
			a.emit(opMOVDA, 0xf0)
			a.emit(opMOVAD, x)
			a.emit(opDIVAB)
			a.Label(done)
			a.emit(opMOVDA, dst)
		}
	}
	for j := 1; j < w; j++ {
		a.emit(opMOVDI, dst+j, 0)
	}
}

// A holds the low byte of a divisor in 1..256.
func guardedRemainder(a *Asm, done string, dst, x int) {
	if dst != x {
		a.emit(opMOVDD, dst, x)
	}
	a.jump(opJZ, done)
	a.emit(opMOVDA, 0xf0)
	a.emit(opMOVAD, x)
	a.emit(opDIVAB)
	a.emit(opMOVDD, dst, 0xf0)
	a.Label(done)
}
