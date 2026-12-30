package ir

func (d declaration) pointerSlot() lvalue {
	t := d.ctype.leaf()
	if d.function && t != nil {
		t = t.element
	}
	return lvalue{ctype: t, source: d.source, row: d.row, atomic: d.atomic, atomicTarget: d.atomicTarget, name: d.name, typ: d.typ, index: -1, stored: d.stored, pointee: d.pointee, record: d.record, layers: d.layers}
}

// Formal parameters and record members use the same element slot.
// The ABI and the containing object's layout supply their own addresses.
func (d declaration) objectSlot() lvalue {
	l := d.pointerSlot()
	l.callback, l.boolean = d.callback, d.boolean
	l.constSlot, l.volatileSlot = d.readOnly, d.volatile
	return l
}

func (l lvalue) isPointer() bool {
	return l.stored != 0 && (l.indirectSlot || l.name != "")
}

// Each byte describes one intermediate pointer object, from the
// innermost slot out. The final pointee and top-level object have
// their own qualifiers. A string keeps signature comparisons exact.
type pointerLayers string

func (q pointerLayers) add(c, v bool) pointerLayers {
	return q + pointerLayers([]byte{byte(pointerQualifiers(c, v))})
}
func (q pointerLayers) inner() pointerLayers { return q[:len(q)-1] }
func (q pointerLayers) outer() pointerKind   { return pointerKind(q[len(q)-1]) }

// Qualifier conversions apply to the immediate target. In T ** that
// target is the inner pointer slot, so the qualifiers of T must match.
func (l lvalue) targetQualifiers() pointerKind {
	if l.layers != "" {
		return l.layers.outer()
	}
	return l.stored
}

func (x *checkedExpr) convertNullPointer(typ Type, ptr *lvalue, t *sourceType) {
	*x = checkedExpr{kind: exLiteral, at: x.at, typ: typ, pointer: ptr, ctype: t}
}

// A null pointer constant takes the other arm's type. Convert only the
// expression node, preserving the types of the declarations it references.
func (p *frontend) convertNullOperand(a, b *checkedExpr) {
	if a.pointer != nil && p.nullPointerConstant(b) {
		b.convertNullPointer(a.typ, a.pointer, a.ctype)
	} else if b.pointer != nil && p.nullPointerConstant(a) {
		a.convertNullPointer(b.typ, b.pointer, b.ctype)
	}
}

// Derive the runtime stride, pointer layers and qualifiers from the
// composite C type using the same projection as a declared pointer.
func (p *frontend) conditionalPointer(x, a, b *checkedExpr) bool {
	p.convertNullOperand(a, b)
	if a.pointer == nil || b.pointer == nil {
		return false
	}
	t := conditionalPointerType(a.ctype, b.ctype)
	if t == nil {
		return false
	}
	d := p.typeDeclaration(t, x.at)
	if p.failed || d.stored == 0 {
		return false
	}
	ptr := d.pointerSlot()
	x.typ, x.pointer, x.ctype = p.pointerType(), &ptr, d.ctype
	x.flow = a.flow
	if x.flow == "" {
		x.flow = b.flow
	}
	return true
}

// C11 6.3.2.3p3 includes an integer constant expression evaluating to
// zero, optionally cast to a pointer to unqualified void.
func (p *frontend) nullPointerConstant(x *checkedExpr) bool {
	if x.kind == exCast && x.ctype != nil && x.ctype.kind == cPointer &&
		x.ctype.element.isVoid() && !x.ctype.element.qualifiers.constant() && !x.ctype.element.qualifiers.volatile() {
		x = x.left
	}
	if !integerConstantTree(x) {
		return false
	}
	if x.kind == exLiteral {
		return x.bits == 0
	}
	n, _ := p.constantTreeValue(x)
	return !p.failed && n == 0
}
