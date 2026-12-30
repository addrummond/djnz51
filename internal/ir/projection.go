package ir

import "slices"

// Project the resolved C type into storage slots and target calling
// conventions. Only a pointer directly around a function uses a selector.
func (p *frontend) typeDeclaration(t *sourceType, at token) declaration {
	if p.failed || t == nil {
		return declaration{}
	}
	if p.depth >= 512 {
		p.fail(at, "nesting too deep")
		return declaration{}
	}
	p.depth++
	defer func() { p.depth-- }()
	var d declaration
	switch t.kind {
	case cScalar:
		d.typ, d.source = t.scalar, t.source
		if d.typ == boolPointee {
			d.typ, d.boolean = Byte, true
		}
	case cRecord:
		d = t.record.layout()
	case cFunction:
		sig := *t.signature
		sig.params = slices.Clone(sig.params)
		for k := range sig.params {
			if sig.formalType(k).stored != 0 {
				sig.params[k] = p.pointerType()
			}
		}
		d = declaration{typ: Uint, callback: &sig}
		d.funcAlias = true
	case cPointer:
		d = p.typeDeclaration(t.element, at)
		if p.failed {
			return declaration{}
		}
		v := *t
		v.element = d.ctype
		t = &v
		switch {
		case d.funcAlias:
			d.funcAlias = false
		case t.element.kind == cArray:
			row := d
			row.dims = append([]int{1}, d.dims...)
			if len(d.extents) > 0 {
				row.extents = append([]extent{{}}, d.extents...)
			} else {
				row.fixedStrides()
			}
			row.length, row.effects = 0, nil
			d = p.rowPointer(d, &row)
		case d.stored != 0:
			d.layers = d.layers.add(d.readOnly, d.volatile)
		default:
			d.makePointer(p.pointerType())
		}
	case cArray:
		d = p.typeArray(t, at, 0)
		d.bindShape()
		d.effects = append(t.effects, d.effects...)
		return d
	}
	d.ctype = t
	d.effects = append(t.effects, d.effects...)
	d.restricted = t.qualifiers&restrictPointer != 0
	d.atomic = t.atomic
	d.readOnly, d.volatile = t.qualifiers.constant(), t.qualifiers.volatile()
	return d
}

func (p *frontend) typeArray(t *sourceType, at token, limit int) declaration {
	var bounds []arrayBound
	var saved []extent
	star := false
	for ; t.kind == cArray; t = t.element {
		if len(bounds) >= 64 {
			p.fail(at, "too many array dimensions")
			return declaration{}
		}
		if len(bounds) > 0 && t.bound == 0 && t.boundValue == nil && t.runtime.count == "" && !t.star {
			p.fail(at, "incomplete array element")
			return declaration{}
		}
		star = star || t.star
		b := arrayBound{at: at, fixed: t.bound, value: t.boundValue}
		if t.runtime.count != "" {
			b.value = &checkedExpr{kind: exName, at: at, typ: Uint, place: &lvalue{name: t.runtime.count, typ: Uint, index: -1}}
		}
		bounds = append(bounds, b)
		saved = append(saved, t.runtime)
	}
	d := p.typeDeclaration(t, at)
	if p.failed {
		return declaration{}
	}
	size := d.elementSize()
	if size == 0 {
		p.fail(at, "expected complete array element type")
		return declaration{}
	}
	// A prototype only needs the ranks and fixed bounds for comparison.
	// Definitions reject [*] before using the row.
	if star {
		for _, b := range bounds {
			d.dims = append(d.dims, b.fixed)
		}
		d.fixedStrides()
		return d
	}
	// An incomplete outer array has no total size. Capture the inner
	// shape normally so dereferencing a pointer to it retains the row stride.
	incomplete := bounds[0].fixed == 0 && bounds[0].value == nil
	if incomplete {
		bounds, saved = bounds[1:], saved[1:]
		if len(bounds) == 0 {
			d.dims = []int{0}
			d.fixedStrides()
			return d
		}
	}
	if saved[0].slot != "" {
		for _, b := range bounds {
			d.dims = append(d.dims, b.fixed)
		}
		d.extents = append(saved, extent{limit: size})
	} else {
		dynamic := slices.ContainsFunc(bounds, func(b arrayBound) bool { return b.value != nil })
		name := ""
		if dynamic {
			name = p.localName("typeof")
		}
		if limit == 0 {
			limit = p.automaticArrayLimit(bounds)
		}
		a := p.planShape(bounds, size, limit, at, name)
		if a == nil {
			return declaration{}
		}
		d.dims, d.extents = a.dims, a.sizes
		if dynamic {
			d.effects = append(d.effects, typeEffect{shape: a})
		}
	}
	if incomplete {
		d.prependUnknownBound()
	} else {
		d.length = d.extents[0].limit / size
	}
	return d
}

// A row's element may itself be a pointer. Its inner layers belong to
// the row layout and must not become layers of the enclosing pointer.
func (p *frontend) rowPointer(d declaration, row *declaration) declaration {
	d = declaration{atomic: d.atomic, callback: d.callback, typ: d.typ, tag: d.tag, fields: d.fields, boolean: d.boolean, source: d.source, readOnly: d.readOnly, volatile: d.volatile, row: row, effects: d.effects}
	d.makePointer(p.pointerType())
	return d
}

func (d *declaration) prependUnknownBound() {
	d.dims = append([]int{0}, d.dims...)
	d.extents = append([]extent{{}}, d.extents...)
	d.length = 0
}
