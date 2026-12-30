package ir

func (l lvalue) voidPointer() bool {
	return l.pointee == Void && l.record.tag == "" && l.layers == ""
}

func (p *lowerer) pointerDifference(l lvalue, ptr, rhs int, op token) int {
	width := l.pointee.Width()
	if l.layers != "" {
		width = p.pointerType().Width()
	} else if l.record.tag != "" {
		width = l.record.layout().elementSize()
	}
	if width == 0 {
		p.invalidPlan(op, "subtraction of void pointers")
		return -1
	}
	// Valid differences stay within one object, including its one-past
	// address. Far pointers share a space tag, so subtract zero-extended
	// offsets and retain the borrow for the signed result.
	if p.model.FarPointers {
		mask := p.value(Uint24, Inst{Op: OpConst, Value: 65535, Line: op.Line})
		ptr = p.binary(OpAnd, op, ptr, mask)
		rhs = p.binary(OpAnd, op, rhs, mask)
	}
	signed := p.pointerType() - 1
	diff := p.convert(p.binary(OpSub, op, ptr, rhs), signed, op)
	if l.row != nil && l.layers == "" {
		diff = p.binary(OpDiv, op, diff, p.convert(p.extentValue(l.row.extents[1], op), signed, op))
	} else if width != 1 {
		diff = p.binary(OpDiv, op, diff, p.value(signed, Inst{Op: OpConst, Value: uint64(width), Line: op.Line}))
	}
	return p.convert(diff, Int24, op)
}
