package ir

import "github.com/addrummond/djnz51/internal/parse"

// Members describe immediate C subobjects. first indexes the flattened
// storage leaves used by placement and lowering, never the name space.
type recordLayout struct {
	members      []recordMember
	names        map[string][]int
	size         int
	block, union bool
}
type recordMember struct {
	name                         string
	typ                          *sourceType
	first, offset                int
	initializer                  int // position among initializable siblings
	anonymous, padding, flexible bool
}

func (d declaration) layoutInfo() *recordLayout {
	if len(d.fields) == 0 {
		return nil
	}
	return d.fields[0].layout
}

// Each path starts in the containing record. Anonymous containers remain
// real subobjects, including when two or more unions occur on one path.
func (d declaration) resolveMember(names ...string) (recordMember, bool) {
	layout := d.layoutInfo()
	var m recordMember
	first, offset := 0, 0
	q := pointerQualifiers(d.readOnly, d.volatile)
	for _, name := range names {
		// Return the blocking member so access diagnostics can distinguish
		// an atomic aggregate from a missing name.
		if m.typ != nil && m.typ.atomic != 0 {
			return m, false
		}
		if layout == nil || len(layout.names[name]) == 0 {
			return recordMember{}, false
		}
		for _, k := range layout.names[name] {
			m = layout.members[k]
			first += m.first
			offset += m.offset
			m.typ = m.typ.qualifiedArray(q)
			q = m.typ.qualifiers
			layout = m.typ.record.layout().layoutInfo()
		}
	}
	m.first, m.offset = first, offset
	return m, len(names) > 0
}

func (p *frontend) memberOffset(spec declaration, path []parse.Designator) uint64 {
	offset := 0
	t := spec.sourceType()
	for _, part := range path {
		if part.Index != nil {
			n, _ := p.integerConstant(part.Index)
			if t.kind != cArray || n >= uint64(t.bound) {
				p.fail(part.At, "offsetof index out of range")
				return 0
			}
			t = t.element
			offset += int(n) * t.size(p.pointerType())
			continue
		}
		d := t.record.layout()
		m, ok := d.resolveMember(part.At.Text)
		if !ok {
			p.fail(part.At, "unknown member %q", part.At.Text)
			return 0
		}
		if d.fields[m.first].bits.width != 0 && m.typ.kind != cRecord && m.typ.kind != cArray {
			p.fail(part.At, "offsetof cannot name a bit-field")
			return 0
		}
		offset += m.offset
		t = m.typ
	}
	return uint64(offset)
}
func (d declaration) fieldOffset(index int) int { return d.fields[index].offset }
func (d declaration) blockRecord() bool         { return d.layoutInfo() != nil && d.layoutInfo().block }

// Pack after the last bit-field has fixed the size of its storage unit.
// A union restarts each alternative at zero. A struct advances once per
// member, regardless of the number of leaves in that member.
func (p *frontend) layoutRecord(tag token, l *recordLayout, fields []field) {
	next := 0
	for j := range l.members {
		m := &l.members[j]
		m.initializer = -1
		if !m.padding && !m.flexible {
			m.initializer = next
			next++
		}
		end := len(fields)
		if j+1 < len(l.members) {
			end = l.members[j+1].first
		}
		f := &fields[m.first]
		if !l.union {
			m.offset = l.size
		}
		width := m.typ.size(p.pointerType())
		if m.flexible {
			width = 0
		}
		if f.bits.width != 0 && m.typ.kind != cArray && m.typ.kind != cRecord {
			width = f.bits.storage.Width()
			if f.bits.shift != 0 {
				m.offset = fields[m.first-1].offset
			}
		}
		leaf := m.typ.leaf()
		if leaf.kind == cRecord {
			nested := leaf.record.layout()
			l.block = l.block || nested.blockRecord() || nested.union() || l.union
		}
		l.block = l.block || m.typ.kind == cArray && !m.flexible
		for k := m.first; k < end; k++ {
			fields[k].offset += m.offset
		}
		l.size = max(l.size, m.offset+width)
	}
	if l.size > maxObjectSize {
		p.fail(tag, "record exceeds %d bytes", maxObjectSize)
	}
	fields[0].layout = l
}
