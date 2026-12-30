package ir

func (s structParam) layout() declaration { return declaration{tag: s.tag, fields: s.fields} }

func (p *lowerer) storedStep(x int, l lvalue, id token) int {
	if l.row != nil && l.layers == "" {
		return p.rowStride(l.row, x, id)
	}
	width := l.pointee.Width()
	switch {
	case l.layers != "":
		width = p.pointerType().Width()
	case l.record.tag != "":
		width = l.record.layout().elementSize()
	case width == 0:
		p.invalidPlan(id, "arithmetic on void pointer")
		return -1
	}
	return p.scaledIndexAs(x, width, p.pointerType(), id)
}

func (p *lowerer) recordParamValue(k int, id token) int {
	if !p.fullParam(k) {
		// A specialized record has no address parameter. Request one for
		// the next pass before it can escape into a runtime pointer.
		p.addresses.require(formal(p.signature.name, k))
		return p.value(p.pointerType(), Inst{Op: OpConst, Line: id.Line})
	}
	return p.load(p.paramSlot(k), id)
}
