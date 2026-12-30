package ir

import (
	"math/big"

	"github.com/addrummond/djnz51/internal/parse"
)

type constantObject struct {
	addressed bool
	members   []uint64
}

// Keep an object for address-taking and a typed value for ordinary reads.
// The binding gains its constant value only after checking the initializer.
func (p *frontend) qualifyConstant(d *declaration, item parse.InitDeclarator, t *constructor) {
	if item.Init == nil {
		p.fail(item.Name, "constexpr requires an initializer")
		return
	}
	if t.kind == cFunction || d.funcAlias || d.volatile || d.atomic != 0 || d.stored != 0 || d.callback != nil || d.restricted || d.tag == "" && d.typ == Void || d.ctype.variablyModified() {
		p.fail(item.Name, "unsupported constexpr type or qualifier")
		return
	}
	for _, f := range d.fields {
		l := memberSlot(f, "")
		if f.volatile || f.union || f.flexible || f.bits.width != 0 || l.stored != 0 || l.atomic != 0 || l.callback != nil {
			p.fail(item.Name, "constexpr requires ordinary arithmetic members")
			return
		}
	}
	d.constexpr, d.readOnly = true, true
	d.ctype = d.sourceType().qualified(true, false, false, 0)
}

func (p *frontend) constantWrites(d *declaration, plan initPlan) {
	if d.length == 0 {
		d.constant = &constantObject{members: make([]uint64, len(d.fields))}
	}
	for j := range plan.writes {
		w := &plan.writes[j]
		if w.kind == recordValue {
			p.fail(w.at, "expected a braced constexpr initializer")
			return
		}
		if p.failed || w.kind != sourceValue {
			continue
		}
		raw, t := p.initialConstant(plan.sources[w.index], w.at)
		l, _ := initSlot(*d, w.index)
		v := p.exactConstant(raw, t, l.typ, l.boolean, w.at)
		w.checked = &checkedExpr{kind: exLiteral, at: w.at, typ: l.typ, bits: v}
		if d.constant != nil && d.tag != "" {
			d.constant.members[w.index] = v
		} else if d.constant != nil {
			d.value = v
		}
	}
}

// Implicit conversions in a constexpr initializer must preserve its value.
// Explicit casts have already been evaluated in their target types.
func (p *frontend) exactConstant(raw uint64, from, to Type, boolean bool, at token) uint64 {
	if p.failed {
		return 0
	}
	if to.real() {
		v := realConvert(int64(raw), from, to)
		stored := realValue(v, to)
		if from.real() {
			if stored == realValue(int64(raw), from) {
				return uint64(v)
			}
		} else {
			// An integer can have more significant bits than a host double.
			integer := new(big.Float).SetUint64(raw)
			if from.Signed() {
				integer.SetInt64(int64(raw))
			}
			if integer.Cmp(big.NewFloat(stored)) == 0 {
				return uint64(v)
			}
		}
	} else if from.real() {
		p.fail(at, "integer constexpr requires an integer constant expression")
		return 0
	} else if (enumValue{bits: raw, negative: from.Signed() && int64(raw) < 0}).fits(enumBase{typ: to, boolean: boolean}) {
		return raw & to.mask()
	}
	p.fail(at, "constexpr initializer is not exactly representable")
	return 0
}
