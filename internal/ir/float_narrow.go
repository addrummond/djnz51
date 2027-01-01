package ir

import "math"

// Match a widened operand and a constant before conversions become calls.
// Keep the source expression's type until the consumer is known. In particular
// an argument to a variadic function may actually need the wide result.
func (f *Func) narrowFloatOps() {
	def := make([]int, len(f.Temps))
	uses := make([]int, len(f.Temps))
	user := make([]int, len(f.Temps))
	for pc := range f.Code {
		i := &f.Code[pc]
		if i.definesTemp() {
			def[i.Dst] = pc
		}
		i.operands(func(v *int) {
			uses[*v]++
			user[*v] = pc
		})
	}
	drop := map[int]bool{}
	for pc := range f.Code {
		i := &f.Code[pc]
		switch i.Op {
		case OpAdd, OpMul, OpDiv, OpLt, OpLe, OpGt, OpGe, OpEq, OpNe:
		default:
			continue
		}
		wide := f.Temps[i.X]
		if !wide.real() || wide == Float24 || uses[i.X] != 1 || uses[i.Y] != 1 {
			continue
		}
		x, c := &f.Code[def[i.X]], &f.Code[def[i.Y]]
		left := x.Op == OpConst
		if left {
			x, c = c, x
		}
		if x.Op != OpConv || c.Op != OpConst {
			continue
		}
		t := f.Temps[x.X]
		if !t.real() || t.Width() >= wide.Width() {
			continue
		}
		v := realValue(int64(c.Value), wide)
		bits := realBits(v, t)
		rounded := realValue(bits, t)
		if f.Temps[i.Dst].real() {
			if uses[i.Dst] != 1 || v != rounded {
				continue
			}
			out := f.Code[user[i.Dst]]
			if out.Op != OpConv || f.Temps[out.Dst] != t || !safeFloatRound(i.Op, left, v, t, wide) {
				continue
			}
			drop[user[i.Dst]] = true
			i.Dst = out.Dst
			def[i.Dst] = pc
		} else if v != rounded {
			if math.IsNaN(v) {
				continue
			}
			// No narrow value equals this constant. For ordered predicates,
			// include the closest narrow neighbor iff it satisfies the original
			// comparison. Keeping the direction preserves unordered NaN results.
			switch i.Op {
			case OpEq, OpNe:
				var result uint64
				if i.Op == OpNe {
					result = 1
				}
				*i = Inst{Op: OpConst, Dst: i.Dst, Value: result, Line: i.Line, Origin: i.Origin}
			case OpLt, OpLe:
				i.Op = OpLt
				if (rounded < v) != left {
					i.Op = OpLe
				}
			case OpGt, OpGe:
				i.Op = OpGt
				if (rounded > v) != left {
					i.Op = OpGe
				}
			}
		}
		c.Value = uint64(bits)
		f.Temps[c.Dst] = t
		if left {
			i.Y = x.X
		} else {
			i.X = x.X
		}
		drop[def[x.Dst]] = true
	}
	if len(drop) != 0 {
		f.filterCode(f.Code, func(pc int, _ Inst) bool { return !drop[pc] })
	}
}

// Both formats share the exponent range. A wide rounding followed by a
// narrow one can differ from a single rounding near a narrow midpoint.
func safeFloatRound(op Operation, left bool, v float64, t, wide Type) bool {
	p := 8*t.Width() - 8
	gap := 8 * (wide.Width() - t.Width())
	if v == 0 || math.IsInf(v, 0) {
		return true
	}
	v = math.Abs(v)
	limit := math.Ldexp(1, gap)
	m, _ := math.Frexp(v)
	short := m*limit == math.Trunc(m*limit)
	switch op {
	case OpAdd:
		// Up to p+2 places of alignment, the exact sum fits in 2p+3
		// bits. Beyond that the smaller addend is less than 1/8 ulp,
		// safely inside even the shorter interval below a power of two.
		return gap >= p+3
	case OpMul:
		// The factor needs at most gap significant bits, and its lowest
		// bit cannot move a subnormal below the wide format's grid.
		return short && v*limit == math.Trunc(v*limit)
	case OpDiv:
		// Write the divisor as d / 2^k with d < limit and k >= 0.
		// In narrow ulps the quotient is an integer divided by d:
		// the output spacing is at most 2^k times the input
		// spacing, including at the subnormal boundary. Unless
		// exactly halfway it misses the midpoint by at least 1/(2d)
		// ulp, more than half a wide ulp.
		return !left && short && v < limit
	}
	return false
}
