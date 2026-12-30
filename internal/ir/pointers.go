package ir

import (
	"fmt"
	"slices"
	"strings"
)

// boolPointee distinguishes _Bool * from unsigned char * during type checking.
// Dereferencing restores the ordinary byte lvalue with boolean conversion.
const boolPointee Type = 0xff

func pointedType(t Type, boolean bool) Type {
	if boolean {
		return boolPointee
	}
	return t
}

func (d declaration) pointedType() Type { return pointedType(d.typ, d.boolean) }

func pointedValue(t Type, name string, index int, kind pointerKind) lvalue {
	l := lvalue{name: name, index: index, stored: kind, typ: t}
	if t == boolPointee {
		l.typ, l.boolean = Byte, true
	}
	return l
}

type pointerKind uint8

const (
	mutablePointer pointerKind = iota + 1
	constPointer
	volatileTarget  pointerKind = 4
	restrictPointer pointerKind = 8
)

func (k pointerKind) constant() bool { return k&constPointer != 0 }

func (k pointerKind) volatile() bool { return k&volatileTarget != 0 }

func (k pointerKind) accepts(src pointerKind) bool {
	return (!src.constant() || k.constant()) && (!src.volatile() || k.volatile())
}

func pointerQualifiers(c, v bool) pointerKind {
	k := mutablePointer
	if c {
		k = constPointer
	}
	if v {
		k |= volatileTarget
	}
	return k
}

func formal(fn string, k int) string { return fmt.Sprintf("$%s.%d", fn, k) }

func (p *phaseContext) paramSlot(k int) lvalue {
	param := p.signature.formalType(k)
	slot := param.bodySlot()
	// A by-value record has a private qualified copy. Its incoming
	// address is just a transport slot, never a volatile C object.
	if param.record.tag != "" && param.stored == 0 {
		slot.volatileSlot = false
	}
	slot.name, slot.index = formal(p.signature.name, k)+".value", -1
	if param.declared == nil {
		slot.typ = p.signature.params[k]
	}
	return slot
}

// The body refers to parameter slots during type checking. Once unreachable
// statements are gone, reads of unmodified byte parameters can use the
// incoming value directly. All other parameters have a private copy,
// including pointer parameters carrying a one-byte array-relative offset.
func (p *lowerer) copyParameters(d declaration, names []string) {
	body := p.fn.Code
	p.fn.Code = nil
	p.fn.Arguments = make([]Argument, len(d.params))
	for k, name := range names {
		p.fn.Arguments[k].Name = name
	}
	for k, typ := range d.params {
		a := &p.fn.Arguments[k]
		if a.Name == "" {
			a.Name = "..."
			if k == len(d.params)-1 && d.tag != "" {
				a.Name = "result pointer"
			}
		}
		param := d.formalType(k)
		a.Slot = len(p.fn.Params)
		a.FullPointer = param.stored != 0 && typ == p.pointerType()
		if t := param.ctype; param.stored != 0 && t != nil {
			a.Restricted = t.qualifiers&restrictPointer != 0
		}
		if param.record.tag != "" && typ == Byte {
			a.Slot = -1
			continue
		}
		index := uint64(len(p.fn.Params))
		p.fn.Params = append(p.fn.Params, typ)
		slot := p.paramSlot(k)
		// Leave unused incoming values unmaterialized. BindArguments can
		// then remove the slot while preserving argument side effects.
		if !slot.volatileSlot && !slices.ContainsFunc(body, func(i Inst) bool {
			return i.Name == slot.name || slices.Contains(i.Bases, slot.name)
		}) {
			continue
		}
		if typ.IsByte() && !slot.volatileSlot && param.stored == 0 && !slices.ContainsFunc(body, func(i Inst) bool {
			for base := range i.addressBases {
				if base == slot.name {
					return true
				}
			}
			return i.Op == OpStore && i.Name == slot.name
		}) {
			for j, i := range body {
				if i.Op == OpLoad && i.Name == slot.name {
					body[j] = Inst{Op: OpParam, Dst: i.Dst, Value: index, Line: i.Line}
				}
			}
			continue
		}
		p.fn.Locals = append(p.fn.Locals, Global{Name: slot.name, Type: slot.typ, Volatile: slot.volatileSlot})
		x := p.value(typ, Inst{Op: OpParam, Value: index, Line: d.pos.Line})
		if param.declared != nil {
			p.rawStore(slot, x, d.pos)
		} else {
			p.emit(Inst{Op: OpStore, Name: slot.name, X: x, Line: d.pos.Line})
		}
	}
	if n := p.pc(); n != 0 {
		for j, i := range body {
			if i.Op == OpJmp || i.Op == OpJz {
				body[j].Target += n
			}
		}
	}
	p.fn.Code = append(p.fn.Code, body...)
}

func (p *lowerer) poolString(id token, parts []byte) string {
	return poolString(&p.program.Tables, parts)
}

func poolString(tables *[]Table, parts []byte) string {
	data := append(slices.Clone(parts), 0)
	for _, t := range *tables {
		if strings.HasPrefix(t.Name, "literal.") && slices.Equal(t.Data, data) {
			return t.Name
		}
	}
	name := fmt.Sprintf("literal.%d", len(*tables))
	*tables = append(*tables, Table{Name: name, Data: data})
	return name
}

func (p *lowerer) advancePointer(l lvalue, id, op token, code Operation, post bool) int {
	one := p.value(Int, Inst{Op: OpConst, Value: 1, Line: id.Line})

	if l.atomic != 0 {
		return p.atomicScalar(l, id, atomicUpdate(code), code, one, -1, seqOrder, post)
	}
	old := p.load(l, id)
	next := p.store(l, p.binary(code, op, old, p.storedStep(one, l, id)), id)
	if post {
		return old
	}
	return next
}

// A callee may access a caller's frame array only if every incoming
// call passes that array. Verify checks the base in each caller in turn.
// The acyclic call graph keeps the owner's frame live until return.
func (p *Program) borrowedArrays() map[string]map[string]bool {
	incoming := map[string]map[string]bool{}
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			if i.Op != OpCall {
				continue
			}
			common, known := incoming[i.Name]
			if !known {
				common = map[string]bool{}
				for _, base := range i.Bases {
					if strings.HasPrefix(base, "@") || strings.HasPrefix(base, "$") {
						common[base] = true
					}
				}
				incoming[i.Name] = common
			} else {
				for name := range common {
					if !slices.Contains(i.Bases[:], name) {
						delete(common, name)
					}
				}
			}
		}
	}
	return incoming
}
