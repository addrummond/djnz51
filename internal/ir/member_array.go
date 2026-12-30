package ir

import "strconv"

// Enumerate storage slots in initializer order. Names here only identify
// physical slots. C member lookup uses recordLayout.names.
func expandMember(fields []field, m recordMember, f field) []field {
	var expand func(*sourceType, string, int)
	expand = func(t *sourceType, path string, off int) {
		switch t.kind {
		case cArray:
			width := f.typ.Width()
			if t.leaf().kind == cRecord {
				width = t.leaf().record.layout().elementSize()
			}
			for e := t.element; e.kind == cArray; e = e.element {
				width *= e.bound
			}
			for i := range t.bound {
				expand(t.element, path+"."+strconv.Itoa(i), off+i*width)
			}
		case cRecord:
			for _, inner := range t.record.fields {
				inner.layout = nil
				if path != "" {
					inner.name = path + "." + inner.name
					if inner.bits.width != 0 {
						inner.bits.backing = path + "." + inner.bits.backing
					}
				}
				inner.volatile = inner.volatile || t.qualifiers.volatile() || t.atomic != 0
				inner.readOnly = inner.readOnly || t.qualifiers.constant()
				inner.union = f.union
				inner.offset += off
				fields = append(fields, inner)
			}
		default:
			v := f
			v.name = path
			v.offset = off
			fields = append(fields, v)
		}
	}
	if m.flexible {
		return append(fields, f)
	}
	expand(m.typ, m.name, 0)
	return fields
}

func (p *frontend) memberArray(d declaration, m recordMember) declaration {
	leaf := p.completeTags(m.typ.leaf())
	a := p.typeDeclaration(leaf, d.pos)
	a.ctype = m.typ
	a.length = 1
	for t := m.typ; t.kind == cArray; t = t.element {
		a.dims = append(a.dims, t.bound)
		a.length *= t.bound
	}
	return a
}
