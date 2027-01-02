package ir

import (
	"slices"

	"github.com/addrummond/djnz51/internal/parse"
)

// A scalarized record uses named slots. Block records and pointers use a
// byte displacement. The latter must evaluate the base exactly once.
type memberAddress struct {
	record *checkedRecord
	field  field
	offset int
}

// Resolve the whole field path against a single checked record location.
// Nested scalarized members need the field index in the outer layout.
func (p *frontend) memberLocation(s *parse.Expr, depth int) (*checkedRecord, recordMember) {
	if depth >= 512 {
		return nil, recordMember{}
	}
	var path []string
	base := s
	arrow := false
	for base.Kind == parse.ExprMember {
		path = append(path, base.Member.Text)
		arrow = base.At.Text == "->"
		base = base.Left
		if arrow {
			break
		}
	}
	slices.Reverse(path)
	var r *checkedRecord
	if arrow {
		r = p.recordIndirection(s.At, base, nil, depth+1, false)
	} else {
		r = p.checkRecord(base, depth+1)
	}
	if r == nil {
		return nil, recordMember{}
	}
	d := r.object
	if d.atomic != 0 {
		p.fail(s.At, "cannot access member of atomic aggregate")
		return nil, recordMember{}
	}
	m, ok := d.resolveMember(path...)
	if !ok {
		if m.typ != nil && m.typ.atomic != 0 {
			p.fail(s.At, "cannot access member of atomic aggregate")
		} else {
			p.fail(s.Member, "unknown field %q", s.Member.Text)
		}
		return nil, recordMember{}
	}
	if p.index != nil {
		tag := d.tag
		for i, name := range path {
			if i == len(path)-1 {
				if id, ok := p.index.Members[tag][name]; ok {
					p.index.Uses[s.Member] = id
				}
				break
			}
			member, _ := d.resolveMember(path[:i+1]...)
			tag = member.typ.record.tag
		}
	}
	return r, m
}

func (p *frontend) checkMember(s *parse.Expr, depth int) *checkedExpr {
	r, m := p.memberLocation(s, depth)
	if r == nil || m.typ.kind == cRecord {
		return nil
	}
	d := r.object
	k := m.first
	f := d.fields[k]
	if m.typ.kind == cArray {
		a := p.memberArray(d, m)
		if a.callback != nil {
			a.name = f.callbackKey
		}
		a.readOnly, a.volatile = a.readOnly || d.readOnly, a.volatile || d.volatile
		x := p.arrayValue(a, s.At)
		x.kind = exMember
		x.register = d.register
		x.valueOnly = r.category == temporaryRecord
		x.member = &memberAddress{record: r, offset: m.offset}
		return x
	}

	// A specialized formal has named fields and no runtime pointer.
	direct := r.category == namedRecord
	if r.base != nil && len(r.indices) == 0 {
		if ptr := r.base.recordArg; ptr != nil && ptr.parameter >= 0 {
			d.name = formal(p.signature.name, ptr.parameter) + ":"
			direct = true
		}
	}
	slot := memberSlot(f, d.name)
	p.completeSlot(&slot)
	slot.constSlot, slot.volatileSlot = d.readOnly || f.readOnly, d.volatile || f.volatile
	x := &checkedExpr{kind: exMember, at: r.at, flow: f.callbackKey, register: d.register, valueOnly: r.category == temporaryRecord}
	if r.category == namedRecord && d.constant != nil && k < len(d.constant.members) {
		x.constexpr, x.bits = true, d.constant.members[k]
	}
	x.ctype = slot.ctype.qualifiedArray(pointerQualifiers(d.readOnly, d.volatile))
	if !direct || d.blockRecord() {
		x.member = &memberAddress{offset: d.fieldOffset(k), record: r, field: f}
		slot.name = d.name
		slot.indirectSlot = slot.stored != 0
	}

	return p.checkedSlot(x, slot)
}

func (p *lowerer) lowerMember(x *checkedExpr) lvalue {
	l := *x.place
	m := x.member

	ref := p.lowerRecord(m.record)
	if p.failed {
		return lvalue{}
	}
	if ref.offset < 0 && !ref.d.blockRecord() {
		slot := memberSlot(m.field, ref.d.name)
		slot.constSlot, slot.volatileSlot = l.constSlot, l.volatileSlot
		return slot
	}
	l.name, l.index = ref.d.name, ref.offset
	if l.index < 0 || m.offset != 0 {
		delta := p.value(Uint, Inst{Op: OpConst, Value: uint64(m.offset), Line: x.at.Line})
		if l.index >= 0 {
			delta = p.binary(OpAdd, x.at, l.index, delta)
		}
		l.index = delta
	}

	return l
}

func (p *lowerer) subobjectAddress(parent *checkedRecord, offset int, at token) int {
	ptr := p.recordBase(p.lowerRecordDesignator(parent), at)
	if offset == 0 {
		return ptr
	}
	delta := p.value(Uint, Inst{Op: OpConst, Value: uint64(offset), Line: at.Line})
	return p.binary(OpAdd, at, ptr, delta)
}
