package ir

import "github.com/addrummond/djnz51/internal/parse"

// Preserve mathematical values when choosing the width of a checked
// operation. A plain integer literal such as 1 need not force a word add.
func (x *checkedExpr) checkedWidth() Type {
	if x.byteConstant() {
		return Byte
	}
	return x.typ
}

// The result object and operands have independent types. In particular,
// the usual arithmetic conversions would lose negative mixed operands.
func (p *frontend) checkIntegerOperation(at token, op Operation, args []*parse.Expr, depth int) *checkedExpr {
	bad := func() *checkedExpr {
		p.fail(at, "checked arithmetic requires a writable integer pointer and two integer operands")
		return nil
	}
	if len(args) != 3 {
		return bad()
	}
	ptr := p.checkExpression(args[0], depth+1)
	if ptr == nil || ptr.pointer == nil || ptr.ctype == nil {
		return bad()
	}
	dst := &checkedExpr{kind: exIndirect, left: ptr, at: at, ctype: ptr.ctype.decay().element}
	if ptr.kind == exAddress {
		dst = ptr.left
	} else if !dst.indirection(ptr) {
		return bad()
	}
	valid := func(x *checkedExpr) bool {
		return x.scalar() && !x.typ.real() && x.ctype != nil && x.ctype.kind == cScalar && x.ctype.scalar != boolPointee && !x.ctype.enumeration && x.ctype.source != plainChar
	}
	if !valid(dst) || !dst.modifiable || !dst.addressable() {
		return bad()
	}
	a, b := p.checkExpression(args[1], depth+1), p.checkExpression(args[2], depth+1)
	if !valid(a) || !valid(b) {
		return bad()
	}
	return &checkedExpr{kind: exCheckedInteger, at: at, op: op, left: dst, right: a, third: b, typ: Byte, boolean: true}
}

func (p *lowerer) checkedInteger(x *checkedExpr) int {
	at := x.at
	dst := p.lowerPlace(x.left)
	a, b := p.lowerExpression(x.right), p.lowerExpression(x.third)
	if p.failed {
		return -1
	}
	ta, tb, t := x.right.checkedWidth(), x.third.checkedWidth(), dst.typ
	cv := func(id int, to Type) int { return p.convert(id, to, at) }
	bin := func(op Operation, a, b int) int { return p.binary(op, at, a, b) }
	lit := func(t Type, n uint64) int { return p.value(t, Inst{Op: OpConst, Value: n, Line: at.Line}) }
	neg := func(id int) int {
		typ := p.fn.Temps[id]
		if !typ.Signed() {
			return lit(Int, 0)
		}
		return bin(OpLt, id, lit(typ, 0))
	}
	var raw, overflow int
	switch {
	case x.op != OpMul && !t.Signed() && !ta.Signed() && !tb.Signed() && max(ta.Width(), tb.Width()) <= t.Width() && t.Width() >= 2:
		u, v := cv(a, t), cv(b, t)
		raw = bin(x.op, u, v)
		if x.op == OpAdd {
			overflow = bin(OpLt, raw, u)
		} else {
			overflow = bin(OpLt, u, v)
		}
	case x.op == OpMul && ta.Width()+tb.Width() > 8:
		// The product may exceed the widest target integer. Compare unsigned
		// magnitudes against the destination limit before wraparound. Replacing
		// a zero divisor by one is safe when the answer is masked by b != 0.
		const w = UlongLong
		magnitude := func(id, sign int) int {
			u := cv(id, w)
			if !p.fn.Temps[id].Signed() {
				return u
			}
			mask := bin(OpSub, lit(w, 0), cv(sign, w))
			return bin(OpSub, bin(OpXor, u, mask), mask)
		}
		sa, sb := neg(a), neg(b)
		u, v := magnitude(a, sa), magnitude(b, sb)
		sign := bin(OpXor, sa, sb)
		limit := lit(w, t.mask())
		if t.Signed() {
			limit = bin(OpAdd, lit(w, t.signBit()-1), cv(sign, w))
		}
		zero := bin(OpEq, v, lit(w, 0))
		safe := bin(OpOr, v, cv(zero, w))
		tooLarge := bin(OpGt, u, bin(OpDiv, limit, safe))
		if !t.Signed() {
			tooLarge = bin(OpOr, tooLarge, bin(OpAnd, sign, bin(OpNe, u, lit(w, 0))))
		}
		overflow = bin(OpAnd, tooLarge, bin(OpEq, zero, lit(Int, 0)))
		raw = bin(OpMul, cv(a, w), cv(b, w))
	case max(ta.Width(), tb.Width()) == 8:
		// Compare the implicit sign-extension limbs as well as the low bits.
		// For addition the high limb is -sign(a)-sign(b)+carry.
		const w = UlongLong
		u, v := cv(a, w), cv(b, w)
		raw = bin(x.op, u, v)
		out := cv(raw, t)
		sa, sb, sr := neg(a), neg(b), neg(out)
		if x.op == OpAdd {
			overflow = bin(OpNe, bin(OpAdd, sa, sb), bin(OpAdd, sr, bin(OpLt, raw, u)))
		} else {
			overflow = bin(OpNe, bin(OpAdd, sa, bin(OpLt, u, v)), bin(OpAdd, sb, sr))
		}
		if t.Width() < 8 {
			overflow = bin(OpOr, overflow, bin(OpNe, raw, cv(out, w)))
		}
	default:
		// Compute exactly in a wider type, then check a round trip through t.
		width := max(ta.Width(), tb.Width()) + 1
		if x.op == OpMul {
			width = ta.Width() + tb.Width()
		}
		w := LongLong
		if width <= 2 {
			w = Int
		} else if width <= 3 {
			w = Int24
		} else if width <= 4 {
			w = Long
		}
		// A negative byte difference wraps above 255 in a word, so
		// the same round trip detects both underflow and overflow.
		if !ta.Signed() && !tb.Signed() && (x.op == OpMul || t == Byte && width == 2) {
			w = unsignedStorage(w)
		}
		raw = bin(x.op, cv(a, w), cv(b, w))
		out := cv(raw, t)
		overflow = bin(OpNe, raw, cv(out, w))
		if w.Signed() != t.Signed() {
			signed := raw
			if t.Signed() {
				signed = out
			}
			overflow = bin(OpOr, overflow, neg(signed))
		}
		raw = out
	}
	p.store(dst, cv(raw, t), at)
	return cv(overflow, Byte)
}
