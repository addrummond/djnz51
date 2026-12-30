package ir

import (
	"slices"

	"github.com/addrummond/djnz51/internal/parse"
)

// Keep the source identities of plain char, short and bool when an
// underlying type is explicit. Their arithmetic representations overlap.
type enumBase struct {
	typ     Type
	source  sourceKind
	boolean bool
}

func (b enumBase) declaration() declaration {
	return declaration{typ: b.typ, source: b.source, boolean: b.boolean, enumeration: true}
}

type enumTag struct {
	enumBase
	fixed, defining bool
	members         map[string]enumValue
}

// Negative values are sign extended. A separate sign distinguishes them
// from positive values in the upper half of unsigned long long.
type enumValue struct {
	bits     uint64
	negative bool
}

func (v enumValue) fits(b enumBase) bool {
	if v.negative {
		return b.typ.Signed() && int64(v.bits) >= -1<<(8*b.typ.Width()-1)
	}
	if b.boolean {
		return v.bits <= 1
	}
	if b.typ.Signed() {
		return v.bits < b.typ.signBit()
	}
	return v.bits <= b.typ.mask()
}

// Prefer an unsigned byte for nonnegative byte ranges. At wider widths,
// prefer the signed type when both types can represent every member.
var enumWidths = [...]Type{Byte, Sbyte, Int, Uint, Int24, Uint24, Long, Ulong, LongLong, UlongLong}

func (entry *enumTag) storage() enumBase {
candidates:
	for _, t := range enumWidths {
		base := enumBase{typ: t}
		for _, v := range entry.members {
			if !v.fits(base) {
				continue candidates
			}
		}
		return base
	}
	return enumBase{}
}

// A successor widens without changing signedness. An explicit expression
// still obeys its own integer conversions and constant overflow constraints.
func (p *frontend) nextEnumerator(id token, previous enumValue, member enumBase, fixed bool) (enumValue, enumBase) {
	if !previous.negative && previous.bits == ^uint64(0) {
		p.fail(id, "enumerator %q exceeds unsigned long long", id.Text)
		return previous, member
	}
	bits := previous.bits + 1
	v := enumValue{bits, previous.negative && bits != 0}
	if fixed || v.fits(member) {
		return v, member
	}
	for _, t := range enumWidths {
		if t.Signed() == member.typ.Signed() && v.fits(enumBase{typ: t}) {
			return v, enumBase{typ: t}
		}
	}
	p.fail(id, "enumerator %q has no wider integer type", id.Text)
	return v, member
}

func (p *frontend) enumType(tag token) declaration {
	for i, scope := range slices.Backward(p.enumTags) {
		if i > 0 && p.recordTags[i-1][tag.Text] != "" {
			break
		}
		if entry := scope[tag.Text]; entry != nil {
			if entry.typ == Void {
				p.fail(tag, "incomplete enum tag %q", tag.Text)
			}
			return entry.declaration()
		}
	}
	p.fail(tag, "unknown enum tag %q", tag.Text)
	return declaration{typ: Int}
}

func (p *frontend) enumSpec(s *parse.Specifiers) declaration {
	operand := s.Operand()
	tag := operand.Tag
	entry := &enumTag{fixed: operand.Underlying != nil}
	if entry.fixed {
		d := p.resolveSpec(operand.Underlying)
		if d.typ == Void || d.typ.real() || d.enumeration ||
			d.stored != 0 || d.callback != nil || d.funcAlias || d.length != 0 || d.tag != "" || len(operand.Underlying.Alignments) != 0 {
			p.fail(operand.Underlying.At, "expected integer underlying type for enum")
			return declaration{}
		}
		entry.enumBase = enumBase{d.typ, d.source, d.boolean}
	}
	var old *enumTag
	if tag.Identifier() {
		scope := p.enumTags[len(p.enumTags)-1]
		old = scope[tag.Text]
		record := p.tags[tag.Text] != nil
		if n := len(p.recordTags); n > 0 {
			record = p.recordTags[n-1][tag.Text] != ""
		}
		if record || old != nil && old.defining {
			p.fail(tag, "duplicate tag %q", tag.Text)
			return declaration{}
		}
		if old != nil {
			if old.fixed != entry.fixed || old.fixed && old.enumBase != entry.enumBase {
				p.fail(tag, "conflicting underlying type for enum %q", tag.Text)
				return declaration{}
			}
			if !operand.Defined {
				return old.declaration()
			}
		}
		scope[tag.Text] = entry
	}
	if !operand.Defined {
		return entry.declaration()
	}
	entry.defining = true
	defer func() { entry.defining = false }()
	entry.members = make(map[string]enumValue, len(operand.Enumerators))
	redeclare := old != nil && old.members != nil
	if redeclare && len(old.members) != len(operand.Enumerators) {
		p.fail(tag, "duplicate tag %q with different enumerators", tag.Text)
		return declaration{}
	}
	member := enumBase{typ: Int}
	var v enumValue
	for i, e := range operand.Enumerators {
		id := e.Name
		if e.Value != nil {
			bits, t := p.integerConstant(e.Value)
			if p.failed {
				return declaration{}
			}
			v = enumValue{bits, t.Signed() && int64(bits) < 0}
			member = enumBase{typ: Int}
			if !v.fits(member) {
				member.typ = t
			}
		} else if i > 0 {
			v, member = p.nextEnumerator(id, v, member, entry.fixed)
			if p.failed {
				return declaration{}
			}
		}
		if entry.fixed {
			member = entry.enumBase
			if !v.fits(member) {
				p.fail(id, "enumerator %q outside underlying type", id.Text)
				return declaration{}
			}
		}
		if redeclare {
			previous, ok := old.members[id.Text]
			_, duplicate := entry.members[id.Text]
			if !ok || duplicate || previous != v {
				p.fail(id, "duplicate tag %q with different enumerators", tag.Text)
				return declaration{}
			}
			d, _ := p.lookup(id)
			member = enumBase{d.typ, d.source, d.boolean}
		} else {
			d := member.declaration()
			d.enumerator, d.value = true, v.bits&member.typ.mask()
			p.bindConstantOrAlias(id, d)
			if p.failed {
				return declaration{}
			}
		}
		entry.members[id.Text] = v
	}
	if !entry.fixed {
		// During the list a constant can have the type of its own
		// initializer. At completion all constants share the member type.
		entry.enumBase = entry.storage()
		if entry.typ == Void {
			p.fail(s.At, "no integer type can represent all enumerators")
			return declaration{}
		}
		if !redeclare {
			scope := p.decls
			if n := len(p.scopes); n > 0 {
				scope = p.scopes[n-1]
			}
			t := entry.typ
			if t.IsByte() {
				t = Int
			}
			for name, v := range entry.members {
				d := scope[name]
				d.typ, d.value = t, v.bits&t.mask()
				scope[name] = d
			}
		}
	}
	return entry.declaration()
}
