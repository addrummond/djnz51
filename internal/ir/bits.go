package ir

import "math/bits"

// knownBits records independent proofs about an integer's representation.
// A bit absent from both sets may take either value. At a join only proofs
// shared by every incoming edge survive.
type knownBits struct{ zero, one uint64 }

func (t Type) mask() uint64 { return 1<<(8*t.Width()) - 1 }
func exactBits(t Type, v uint64) knownBits {
	m := t.mask()
	return knownBits{m &^ v, m & v}
}
func (a knownBits) meet(b knownBits) knownBits {
	return knownBits{a.zero & b.zero, a.one & b.one}
}
func (a knownBits) exact(t Type) bool { return a.zero|a.one == t.mask() }
func (a knownBits) resize(src, dst Type) knownBits {
	m := dst.mask()
	extra := m &^ src.mask()
	sign := uint64(1) << (8*src.Width() - 1)
	if !src.Signed() || a.zero&sign != 0 {
		a.zero |= extra
	} else if a.one&sign != 0 {
		a.one |= extra
	}
	return knownBits{a.zero & m, a.one & m}
}

// Carry into each bit is monotone in both unsigned operands. Compare the
// carries for their least and greatest possible bit patterns. Subtraction
// uses x + ~y + 1. Unknown operand bits still make that sum bit unknown.
func (a knownBits) sum(b knownBits, subtract bool) knownBits {
	var carry uint64
	if subtract {
		b = knownBits{b.one, b.zero}
		carry = 1
	}
	lo, hi := a.one+b.one+carry, ^a.zero+^b.zero+carry
	diff := (lo ^ a.one ^ b.one) ^ (hi ^ a.zero ^ b.zero)
	mask := (a.zero | a.one) & (b.zero | b.one) &^ diff
	return knownBits{mask &^ lo, mask & lo}
}

// Reuse the evaluator for fully known operations, including signed
// overflow and shift checks. Unknown data never supplies a guessed bit.
func (e *evaluator) integerBits(f *Func, i Inst, v []knownBits) knownBits {
	t := f.Temps[i.Dst]
	switch i.Op {
	case OpConst:
		if !i.DepthLimit {
			return exactBits(t, i.Value)
		}
		return knownBits{}
	case OpLookup:
		if !i.Volatile && i.Atomic == nil && v[i.X].exact(f.Temps[i.X]) {
			if r := e.expression(f, i, number(v[i.X].one), evalValue{}, nil); r.known {
				return exactBits(t, r.bits)
			}
		}
		return knownBits{}
	case OpConv:
		return v[i.X].resize(f.Temps[i.X], t)
	case OpAnd, OpOr, OpXor, OpShl, OpShr, OpAdd, OpSub, OpMul, OpDiv, OpMod, OpEq, OpNe, OpLt, OpLe, OpGt, OpGe:
	default:
		return knownBits{}
	}
	a, b := v[i.X], v[i.Y]
	x, y := f.Temps[i.X], f.Temps[i.Y]
	if a.exact(x) && b.exact(y) {
		r := e.expression(f, i, number(a.one), number(b.one), nil)
		if r.known {
			return exactBits(t, r.bits)
		}
		return knownBits{}
	}
	switch i.Op {
	case OpAnd:
		return knownBits{a.zero | b.zero, a.one & b.one}
	case OpOr:
		return knownBits{a.zero & b.zero, a.one | b.one}
	case OpXor:
		return knownBits{a.zero&b.zero | a.one&b.one, a.zero&b.one | a.one&b.zero}
	case OpMul:
		// The unsigned product fits in the sum of the operand bit widths.
		n := bits.Len64(x.mask()&^a.zero) + bits.Len64(y.mask()&^b.zero)
		return knownBits{zero: t.mask() & (^uint64(0) << n)}
	case OpAdd, OpSub:
		return a.sum(b, i.Op == OpSub)
	case OpShl, OpShr:
		n := b.one
		if !b.exact(y) || n >= uint64(t.Width()*8) {
			return knownBits{}
		}
		m := t.mask()
		if i.Op == OpShl {
			return knownBits{(a.zero<<n | (1<<n - 1)) & m, a.one << n & m}
		}
		fill := m &^ (m >> n)
		sign := m ^ (m >> 1)
		r := knownBits{a.zero >> n, a.one >> n}
		if !t.Signed() || a.zero&sign != 0 {
			r.zero |= fill
		} else if a.one&sign != 0 {
			r.one |= fill
		}
		return r
	case OpEq, OpNe, OpLt, OpLe, OpGt, OpGe:
		// Known bits bound each unsigned operand even at a loop header.
		// Normalize to a strict comparison, optionally negating its result.
		if !x.Signed() && !x.real() && i.Op != OpEq && i.Op != OpNe {
			if i.Op == OpGt || i.Op == OpLe {
				a, b = b, a
			}
			negate := i.Op == OpGe || i.Op == OpLe
			less := x.mask()&^a.zero < b.one
			if less || a.one >= x.mask()&^b.zero {
				if less != negate {
					return exactBits(t, 1)
				}
				return exactBits(t, 0)
			}
		}
		if (i.Op == OpEq || i.Op == OpNe) && (a.zero&b.one|b.zero&a.one) != 0 {
			if i.Op == OpEq {
				return exactBits(t, 0)
			}
			return exactBits(t, 1)
		}
		return knownBits{zero: t.mask() &^ 1}
	}
	return knownBits{}
}
