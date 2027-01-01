package ir

// C applies the constraints of simple assignment to initializers, named
// arguments and return values. Check the source type before choosing an ABI
// representation. A pointer may still carry a named base.
func (p *frontend) convertedValue(x *checkedExpr, dst lvalue) *checkedExpr {
	if x == nil {
		return nil
	}
	switch {
	case dst.stored != 0:
		if p.matchesSlot(x, dst) {
			return x
		}
	case dst.callback != nil:
		if p.nullPointerConstant(x) {
			x.convertNullCallback(dst.callback)
		}
		if x.cb != nil && sameCallback(x.cb.sig, dst.callback) {
			return x
		}
	case dst.boolean && (x.pointer != nil || x.cb != nil):
		// The cast materializes a full address before comparing with zero.
		return &checkedExpr{kind: exCast, left: x, at: x.at, typ: Byte, boolean: true, ctype: &sourceType{scalar: boolPointee}}
	case x.scalar():
		return x
	}
	return nil
}

func (p *frontend) assignmentValue(x *checkedExpr, dst lvalue, context string) *checkedExpr {
	v := p.convertedValue(x, dst)
	if v != nil || x == nil || p.failed {
		return v
	}
	switch {
	case dst.callback != nil || x.cb != nil || x.ctype != nil && x.ctype.containsCallback():
		p.fail(x.at, "incompatible callback %s", context)
	case dst.stored != 0:
		switch {
		case dst.record.tag != "" && dst.layers == "":
			p.fail(x.at, "incompatible struct pointer %s", context)
		case x.pointer != nil && dst.atomicTarget != x.pointer.atomicTarget:
			p.fail(x.at, "incompatible atomic pointer %s", context)
		case x.pointer != nil && !dst.targetQualifiers().accepts(x.pointer.targetQualifiers()):
			p.pointerCompatible(x.at, dst.targetQualifiers(), dst.pointee, x.pointer.targetQualifiers(), x.pointer.pointee)
		default:
			p.fail(x.at, "incompatible pointer %s", context)
		}
	case x.pointer != nil:
		p.fail(x.at, "pointer escape into scalar %s", context)
	case x.typ == Void:
		p.fail(x.at, "void expression in %s", context)
	}
	return nil
}

func (p *frontend) matchesSlot(x *checkedExpr, l lvalue) bool {
	if p.nullPointerConstant(x) {
		x.convertNullPointer(p.pointerType(), &l, l.ctype)
		return true
	}
	// The byte-string extension also permits unsigned char elements.
	// It applies to array decay only, never to &"..." or nested pointers.
	if x.kind == exString && x.ctype.kind == cArray && x.ctype.element.scalar == Byte && l.ctype != nil && l.ctype.kind == cPointer {
		t := l.ctype.element
		if t.kind == cScalar && t.scalar == Byte && t.atomic == 0 {
			if t.source != plainChar {
				p.extension(x.at, "C11 requires a cast from a string literal to an unsigned char pointer")
			}
			return true
		}
	}
	return x.pointer != nil && x.ctype != nil && l.ctype.accepts(x.ctype.decay())
}
