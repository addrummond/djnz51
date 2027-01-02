package ir

import "github.com/addrummond/djnz51/internal/parse"

// A generic selection retains its chosen operand's value category. Resolve
// it before deciding whether & cancels an indirection or suppresses decay.
func (p *frontend) checkAddress(e *parse.Expr, at token, depth int) *checkedExpr {
	if e == nil || depth >= 512 || p.failed {
		return nil
	}
	switch e.Kind {
	case parse.ExprGeneric:
		if a := p.selectAssociation(e, depth); a != nil {
			defer p.enterSelection(a)()
			return p.checkAddress(a.Value, at, depth+1)
		}
		return nil
	case parse.ExprPrefix:
		// &* never accesses the pointee, even for a null or void pointer.
		if e.At.Text == "*" {
			v := p.checkExpression(e.Left, depth+1)
			if v == nil || v.pointer == nil && v.cb == nil {
				return nil
			}
			v.modifiable, v.valueOnly = false, true
			v.ctype = unqualifiedValue(v.ctype)
			return v
		}
	case parse.ExprName, parse.ExprIndex, parse.ExprMember, parse.ExprCompound:
		if r := p.addressedRecord(e, depth); r != nil {
			return p.recordAddress(r)
		}
	}
	return p.locationAddress(p.checkExpression(e, depth), at)
}

func (p *frontend) recordAddress(r *checkedRecord) *checkedExpr {
	if r.category == temporaryRecord {
		return nil
	}
	d := r.object
	if d.register {
		p.fail(r.at, "cannot take address of register object")
		return nil
	}
	l := d.elementPointer()
	t := d.sourceType().leaf().qualifiedArray(l.stored)
	return &checkedExpr{kind: exRecordAddress, ctype: t.pointer(), at: r.at, typ: p.pointerType(), pointer: &l, recordArg: &checkedRecordPointer{parameter: -1, target: r}}
}

// The checked location supplies qualifiers and storage. A named scalar
// can travel as a base and displacement. Members and literals need their
// computed address even if their enclosing object has a name.
func (p *frontend) locationAddress(a *checkedExpr, at token) *checkedExpr {
	if a == nil || a.valueOnly {
		return nil
	}
	if a.register || a.array != nil && a.array.register {
		p.fail(a.at, "cannot take address of register object")
		return nil
	}
	if a.kind == exName && a.constexpr {
		if d, ok := p.lookup(a.at); ok && d.constant != nil {
			d.constant.addressed = true
		}
	}
	if a.cb != nil && a.ctype.kind == cFunction {
		a.ctype = a.ctype.pointer()
		return a
	}
	x := &checkedExpr{kind: exAddress, typ: p.pointerType(), at: at, left: a, ctype: a.ctype.pointer(), flow: a.flow}
	switch {
	case a.kind == exSubrow:
		x.kind, x.rowAction = exSubrow, addressRow
		x.pointer, x.base = a.left.pointer, a.left.base
		x.left, x.right = a.left, a.right
	case a.array != nil && a.ctype.kind == cArray:
		a.pointer = a.array.arrayPointer(true)
		a.ctype, a.base = x.ctype, ""
		return a
	case a.kind == exIndex:
		x.pointer, x.base, x.table = a.left.pointer, a.left.base, a.left.table
	case a.place == nil || a.place.bits.width != 0:
		return nil
	case a.pointer != nil:
		l := *a.pointer
		l.layers = l.layers.add(!a.modifiable, a.place.volatileSlot)
		x.pointer = &l
	default:
		if a.kind == exName {
			x.base = a.place.name
		}
		x.pointer = &lvalue{stored: pointerQualifiers(!a.modifiable, a.place.volatileSlot), source: a.place.source, pointee: pointedType(a.typ, a.place.boolean), atomicTarget: a.place.atomic}
	}
	return x
}

func (p *frontend) namedObject(d declaration, id token) *checkedExpr {
	slot := d.objectSlot()
	slot.index = -1
	x := &checkedExpr{kind: exName, at: id, constexpr: d.constant != nil, bits: d.value, register: d.register, ctype: d.sourceType(), flow: d.name}
	return p.checkedSlot(x, slot)
}

func (p *frontend) checkedSlot(x *checkedExpr, slot lvalue) *checkedExpr {
	x.place, x.typ, x.modifiable = &slot, slot.typ, !slot.constSlot
	if slot.stored != 0 {
		x.pointer = &slot
		x.typ = p.pointerType()
	} else if slot.callback != nil {
		x.cb = &callbackRef{sig: slot.callback}
	}
	return x
}
