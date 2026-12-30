package ir

// A record is either scalarized, an indexed array element, or an indirect
// object (empty name). Evaluate the subscript or address only once.
type recordRef struct {
	d      declaration
	offset int
}

func directRecord(d declaration) recordRef { return recordRef{d, -1} }

func (d declaration) recordType() structParam { return structParam{d.tag, d.fields} }

func (p *lowerer) recordTemp(s structParam, at token) recordRef {
	d := s.layout()
	d.name = p.localName("record")
	d.pos = at
	p.defineObject(d)
	return directRecord(d)
}

func (p *lowerer) recordBase(r recordRef, at token) int {
	if p.failed {
		return -1
	}
	if r.d.name == "" {
		return r.offset
	}
	if r.offset < 0 {
		return p.address(r.d.storageBase(), p.value(Byte, Inst{Op: OpConst, Line: at.Line}), at)
	}
	return p.indexedAddress(r.d.name, r.offset, at)
}

func (p *lowerer) recordUnit(r recordRef, f field, offset int, at token) lvalue {
	l := lvalue{name: r.d.name, typ: f.storageType(), index: r.offset, volatileSlot: r.d.volatile || f.volatile}
	if f.slot != nil {
		l.atomic = f.slot.atomic
	}
	if l.index < 0 && r.d.blockRecord() {
		l.index = p.value(Int, Inst{Op: OpConst, Value: uint64(offset), Line: at.Line})
	} else if l.index < 0 {
		l.name += "." + f.name
	} else if offset != 0 {
		delta := p.value(Uint, Inst{Op: OpConst, Value: uint64(offset), Line: at.Line})
		l.index = p.binary(OpAdd, at, l.index, delta)
	}
	return l
}

// Copy each physical storage unit once. Bit-fields share their backing
// unit, and a union's widest member covers the entire representation.
func (p *lowerer) copyRecord(dst, src recordRef, at token) {
	if !p.failed && (dst.d.atomic != 0 || src.d.atomic != 0) {
		defer p.beginAtomic(at, "copy", seqOrder, true)()
	}
	if p.failed {
		return
	}
	if dst.d.blockRecord() {
		for offset := range dst.d.elementSize() {
			f := field{typ: Byte}
			x := p.load(p.recordUnit(src, f, offset, at), at)
			p.store(p.recordUnit(dst, f, offset, at), x, at)
		}
		return
	}
	offset := 0
	for _, f := range dst.d.fields {
		width := f.storageType().Width()
		if width == 0 || f.union && width != dst.d.elementSize() {
			continue
		}
		x := p.load(p.recordUnit(src, f, offset, at), at)
		p.store(p.recordUnit(dst, f, offset, at), x, at)
		if f.union {
			break
		}
		offset += width
	}
}

// Incoming addresses are borrowed only while making the private copies.
// Enter them as ordinary locals so &param and member assignments use the
// same paths as other automatic objects.
func (p *frontend) recordParameters(a *checkedAction) {
	for k := range p.signature.params {
		s := p.signature.formalType(k).record
		if s.tag == "" || p.signature.formalType(k).stored != 0 {
			continue
		}
		for name, n := range p.params {
			if n != k {
				continue
			}
			d := s.layout()
			d.pos = p.signature.pos
			d.name = p.localName("record")
			d.readOnly = p.signature.formalType(k).constSlot
			d.volatile = p.signature.formalType(k).volatileSlot
			p.scopes[len(p.scopes)-1][name] = d
			a.locals = append(a.locals, checkedLocal{object: d, parameter: k, copyParam: true})
			break
		}
	}
}

func (d declaration) immutableRecord() bool {
	if d.readOnly {
		return true
	}
	for _, f := range d.fields {
		if f.readOnly {
			return true
		}
	}
	return false
}
