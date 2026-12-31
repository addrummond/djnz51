package mcs51

import (
	"math/bits"

	"github.com/addrummond/djnz51/internal/ir"
)

// An unsigned product by a power of two can reuse the dying input like
// a left shift. Both allocation and emission must recognize the same
// literal, including when it is the left operand.
func (fr *frame) productShift(f ir.Func, i ir.Inst) (src, count int) {
	t := f.Temps[i.Dst]
	switch t {
	case ir.Uint, ir.Uint24, ir.Ulong, ir.UlongLong:
	default:
		return 0, 0
	}
	src, factor := i.X, fr.slots[i.Y]
	if factor < literalBase {
		src, factor = i.Y, fr.slots[i.X]
	}
	if factor < literalBase {
		return 0, 0
	}
	k := factor - literalBase
	// Allocation can try an overflowing frame before checking RAM fit.
	n := width(t)
	if k+n > len(fr.literals) {
		return 0, 0
	}
	var v uint64
	for j := range n {
		v |= uint64(fr.literals[k+j]) << (8 * j)
	}
	// The octet multiplier already doubles wide values with a shift.
	// Preserve its register allocation for that case.
	if v < 2 || v == 2 && n > 2 || bits.OnesCount64(v) != 1 {
		return 0, 0
	}
	return src, bits.TrailingZeros64(v)
}

// Move surviving bytes high to low before clearing the low bytes, so
// in-place shifts are safe. A narrow operand needs zero extension
// before the remaining bit shifts can propagate carry through it.
func shiftLeftConstant(a *Asm, here string, d, x, input, w, count int) {
	skip := min(w, count/8)
	lanes := w - skip
	if lanes > 0 {
		if input < lanes || skip != 0 && lanes > 1 && x == d {
			emitShift(a, here, ir.OpShl, d+skip, x, -1, input, lanes, 0, false, false)
			x = d + skip
		}
		emitShift(a, here, ir.OpShl, d+skip, x, -1, lanes, lanes, count%8, false, false)
	}
	for k := range skip {
		a.emit(opMOVDI, d+k, 0)
	}
}

// Skip complete low bytes. A right rotate reads high to low, so an
// in-place shift must first slide the surviving bytes down low to high.
// The destination has room for intermediate bytes even for a narrow use.
func shiftRightConstant(a *Asm, here string, d, x, n, w, count int) {
	skip := min(count/8, n)
	lanes := n - skip
	if lanes > 0 {
		if skip > 0 && lanes > 1 && d == x {
			emitShift(a, here, ir.OpShr, d, x, -1, n, lanes, skip*8, false, false)
		} else {
			x += skip
		}
		emitShift(a, here, ir.OpShr, d, x, -1, lanes, min(w, lanes), count%8, false, false)
	}
	for j := lanes; j < w; j++ {
		a.emit(opMOVDI, d+j, 0)
	}
}

// multiplyOctet computes the low n bytes of x*y for y in 0..255.
// Each partial product plus the incoming byte in R1 is at most
// 255*255 + 254, so its high byte and carry fit in R1.
func multiplyOctet(a *Asm, here string, d, x, y, n int, upper bound, literals []byte) {
	if y >= literalBase && literals[y-literalBase] == 2 {
		emitShift(a, here, ir.OpShl, d, x, -1, n, n, 1, false, false)
		return
	}
	for k := range n {
		if upper>>(8*k) == 0 && k > 0 {
			a.emit(opMOVDD, d+k, 1)
			for j := k + 1; j < n; j++ {
				a.emit(opMOVDI, d+j, 0)
			}
			return
		}
		a.emit(opMOVDD, 0xf0, y)
		a.emit(opMOVAD, x+k)
		a.emit(opMULAB)
		if k != 0 {
			a.emit(opADD, 1)
		}
		a.emit(opMOVDA, d+k)
		if k == 0 {
			a.emit(opMOVRD, 1, 0xf0)
		} else if k < n-1 {
			a.emit(opMOVAD, 0xf0)
			a.emit(opADDCI, 0)
			a.emit(opMOVRA, 1)
		}
	}
}

// signedDivide divides unsigned magnitudes, including the signed minima.
// The original operands stay live for the final sign test.
func signedDivide(a *Asm, op ir.Operation, here string, d, x, y, scratch, n, divisor int) {
	// Negate a word if the sign bit in A is set.
	negate := func(dst int, done string) {
		a.emit(opRLC)
		a.jump(opJNC, done)
		a.emit(opCLR)
		for k := range n {
			a.emit(opCLR_A)
			a.emit(opSUBB, dst+k)
			a.emit(opMOVDA, dst+k)
		}
		a.Label(done)
	}
	magnitude := func(dst, src int, done string) {
		for k := range n - 1 {
			a.emit(opMOVDD, dst+k, src+k)
		}
		a.emit(opMOVAD, src+n-1)
		a.emit(opMOVDA, dst+n-1)
		negate(dst, done)
	}
	if divisor != 0 {
		magnitude(d, x, here+".absx")
		divideImmediate(a, op, here, d, d, n, divisor)
	} else {
		// R6:R7 hold a word. A wider divisor needs a second private scratch area
		// to avoid overwriting live byte arguments in R4:R5.
		div := 6
		if n > 2 {
			div = scratch + n
		}
		magnitude(scratch, x, here+".absx")
		magnitude(div, y, here+".absy")
		wideArithmetic(a, op, here, d, scratch, div, scratch, n)
	}
	a.emit(opMOVAD, x+n-1)
	if op == ir.OpDiv && divisor == 0 {
		a.emit(opXRL, y+n-1)
	}
	negate(d, here+".signed")
}

// Consume x from the most significant bit. Multiplication doubles the
// partial product before adding y for a set bit. Division shifts the next
// bit into the remainder, then fills the freed quotient bit in scratch.
// The prefix consumed so far fits in n bytes, as does its remainder.
func wideArithmetic(a *Asm, op ir.Operation, here string, d, x, y, scratch, n int) {
	for k := range n {
		if x != scratch {
			a.emit(opMOVDD, scratch+k, x+k)
		}
		a.emit(opMOVDI, d+k, 0)
	}
	var input, result [8]int
	for k := range n {
		input[k], result[k] = scratch+k, d+k
	}
	arithmeticLoop(a, op, here, input[:n], result[:n], y)

	if op == ir.OpDiv {
		for k := range n {
			a.emit(opMOVDD, d+k, scratch+k)
		}
	}
}

// Use a common register layout whenever no other values survive.
// R2..R5 deliver the result. R0 counts bits, leaving R6, R7, R1 and B
// for the second shifting word. Only y needs a frame slot in the loop.
func bankLong(a *Asm, op ir.Operation, here string, d, x, y, scratch int) {
	input, result := []int{2, 3, 4, 5}, []int{6, 7, 1, 0xf0}
	if op == ir.OpMul {
		input, result = result, input
	}
	for k := range 4 {
		a.emit(opMOVDD, scratch+k, y+k)
	}
	// Overlapping register copies into R2..R5 run low to high.
	// Save the high half first when copying into R6,R7,R1,B.
	for j := range 4 {
		k := j
		if op == ir.OpMul {
			k = 3 - j
		}
		if input[k] != x+k {
			a.emit(opMOVDD, input[k], x+k)
		}
	}
	for _, r := range result {
		a.emit(opMOVDI, r, 0)
	}
	arithmeticLoop(a, op, here, input, result, scratch)
	if op == ir.OpMod {
		for k, r := range result {
			a.emit(opMOVDD, d+k, r)
		}
	} else if d != 2 {
		for j := range 4 {
			k := 3 - j
			a.emit(opMOVDD, d+k, 2+k)
		}
	}
}

func arithmeticLoop(a *Asm, op ir.Operation, here string, scratch, d []int, y int) {
	n := len(d)
	shift := func(base []int) {
		for k := range n {
			a.emit(opMOVAD, base[k])
			a.emit(opRLC)
			a.emit(opMOVDA, base[k])
		}
	}
	loop, next := here+".bits", here+".next"
	a.emit(opMOVRI, 0, 8*n)
	a.Label(loop)
	a.emit(opCLR)
	if op == ir.OpMul {
		shift(d)
		// Bits shifted into scratch cannot reach carry until iteration
		// 8*n+1. Only the original multiplier bits select additions.
		shift(scratch)
		a.jump(opJNC, next)
		add := opADD
		for k := range n {
			a.emit(opMOVAD, d[k])
			a.emit(add, y+k)
			add = opADDC
			a.emit(opMOVDA, d[k])
		}
	} else {
		shift(scratch)
		shift(d)
		// Before each shift the remainder is bounded by the prefix
		// already consumed (at most 8*n-1 bits), so the shift clears carry. bankLong owns R1 and B for n == 4.
		subtractIfEnough(a, d, y, []int{1, 0xf0}, next)
		a.emit(opINC, scratch[0])
	}
	a.Label(next)
	if n > 4 {
		// The 64-bit loop can exceed DJNZ's signed byte displacement.
		// JNZ supports the assembler's long-branch expansion.
		a.emit(opDEC, 0)
		a.emit(opMOVAD, 0)
		a.jump(opJNZ, loop)
	} else {
		a.jump(opDJNZR0, loop)
	}
}

// Reject signed byte conversions since they can turn 128 into -128.
// Mark single-use literals and conversions that can be consumed as immediates
// by an unfused division, avoiding both materialization and scratch.
func smallDivisors(f ir.Func, p plan) map[int]int {
	var immediate map[int]int
	var uses []int
	var defs []*ir.Inst
	for _, op := range f.Code {
		if (op.Op != ir.OpDiv && op.Op != ir.OpMod) || p.folded[op.Dst] {
			continue
		}
		if uses == nil {
			uses = make([]int, len(f.Temps))
			defs = make([]*ir.Inst, len(f.Temps))
			for pc, i := range f.Code {
				operands(i, func(id int) { uses[id]++ })
				if (i.Op == ir.OpConst || i.Op == ir.OpConv) && f.Temps[i.Dst] != ir.Sbyte {
					defs[i.Dst] = &f.Code[pc]
				}
			}
		}
		id := op.Y
		for uses[id] == 1 && defs[id] != nil && defs[id].Op == ir.OpConv {
			id = defs[id].X
		}
		c := defs[id]
		if uses[id] != 1 || c == nil || c.Op != ir.OpConst || c.Value < 1 || c.Value > 128 {
			continue
		}
		if immediate == nil {
			immediate = map[int]int{}
		}
		for k := op.Y; ; k = defs[k].X {
			immediate[k] = int(c.Value)
			if k == id {
				break
			}
		}
	}
	return immediate
}

// Both source operations use the same loop. The following digit
// conversion and store belong only to the remainder expression.
func shiftDividePair(a *Asm, loop, next string, base, n, divisor, remLine, divLine int) {
	start := len(a.nodes)
	shiftDivide(a, loop, next, base, n, divisor, true)
	if !a.multi {
		return
	}
	var extra *sourceID
	if divLine > 0 && divLine != remLine {
		extra = &sourceID{line: divLine}
	}
	for j := start; j < len(a.nodes); j++ {
		if a.nodes[j].kind == instructionNode {
			a.nodes[j].line = remLine
			a.nodes[j].also = extra
		}
	}
}

// shiftDivide leaves the remainder in R1. Its maximum value before a
// shift is divisor-1, so the next bit fits without carry for divisors
// through 128. Each shift frees one bit for the optional quotient.
func shiftDivide(a *Asm, loop, next string, base, n, divisor int, quotient bool) {
	a.emit(opMOVRI, 0, 8*n)
	a.emit(opMOVRI, 1, 0)
	a.Label(loop)
	a.emit(opCLR)
	for k := range n {
		a.emit(opMOVAD, base+k)
		a.emit(opRLC)
		a.emit(opMOVDA, base+k)
	}
	a.emit(opMOVAR, 1)
	a.emit(opRLC)
	a.emit(opMOVRA, 1)
	a.emit(opSUBBI, divisor)
	a.jump(opJC, next)
	a.emit(opMOVRA, 1)
	if quotient {
		a.emit(opINC, base)
	}
	a.Label(next)
	a.jump(opDJNZR0, loop)
}

func divideImmediate(a *Asm, op ir.Operation, here string, d, x, n, divisor int) {
	if op == ir.OpMod && divisor&(divisor-1) == 0 {
		a.emit(opMOVAD, x)
		a.emit(opANLI, divisor-1)
		a.emit(opMOVDA, d)
	} else {
		// Shift a private result copy. The dividend can still have later uses.
		if d != x {
			for k := range n {
				a.emit(opMOVDD, d+k, x+k)
			}
		}
		if divisor == 1 {
			return
		}
		shiftDivide(a, here+".shortdiv", here+".next", d, n, divisor, op == ir.OpDiv)
		if op == ir.OpDiv {
			return
		}
		a.emit(opMOVDR, d, 1)
	}
	a.emit(opCLR_A)
	for k := 1; k < n; k++ {
		a.emit(opMOVDA, d+k)
	}
}

// multiplyWord uses three byte products modulo 2^16. For wider results
// both inputs are known unsigned words. Add the two cross products at
// byte one, propagating each carry through the high half.
func multiplyWord(a *Asm, here string, d, x, y, n int) {
	product := func(i, j int) {
		a.emit(opMOVDD, 0xf0, y+j)
		a.emit(opMOVAD, x+i)
		a.emit(opMULAB)
	}
	product(0, 0)
	a.emit(opMOVDA, d)
	if n == 2 {
		a.emit(opMOVRD, 1, 0xf0)
		product(0, 1)
		a.emit(opADD, 1)
		a.emit(opMOVRA, 1)
		product(1, 0)
		a.emit(opADD, 1)
		a.emit(opMOVDA, d+1)
		return
	}
	a.emit(opMOVDD, d+1, 0xf0)
	product(1, 1)
	a.emit(opMOVDA, d+2)
	if n == 4 {
		a.emit(opMOVDD, d+3, 0xf0)
	}
	for i, suffix := range []string{".cross0", ".cross1"} {
		product(i, 1-i)
		a.emit(opADD, d+1)
		a.emit(opMOVDA, d+1)
		a.emit(opMOVAD, 0xf0)
		a.emit(opADDC, d+2)
		a.emit(opMOVDA, d+2)
		if n == 4 {
			a.jump(opJNC, here+suffix)
			a.emit(opINC, d+3)
			a.Label(here + suffix)
		}
	}
}
