package ir

import "github.com/addrummond/djnz51/internal/parse"

// Resolve a declaration's shared base independently of its declarators.
func (p *frontend) resolveSpec(s *parse.Specifiers) declaration {
	var d declaration
	var have, exclusive bool
	for _, v := range s.Sequence {
		if v.Kind != parse.TypeSpecifier {
			continue
		}
		single := v.Operand != nil
		switch v.At.Text {
		case "float", "__float24", "void", "_Bool", "bool":
			single = true
		}
		if have && (single || exclusive) {
			p.fail(v.At, "conflicting type specifiers")
			return d
		}
		have, exclusive = true, single
	}
	operand := s.Operand()
	if operand.Underlying != nil && !operand.Defined {
		p.fail(s.At, "fixed enum declaration without a definition must stand alone")
		return d
	}
	if operand.BitWidth != nil || s.Inferred {
		p.fail(s.At, "unsupported type specifier %q", s.At.Text)
		return d
	}
	switch {
	case operand.Typeof != nil:
		d = p.typeof(operand.Typeof)
		if len(d.effects) > 0 && !p.signature.function && p.actionPlan == nil {
			p.fail(s.At, "variably modified type requires block or prototype scope")
		}
	case operand.Atomic != nil:
		inner := operand.Atomic
		t := p.namedType(inner)
		if t == nil {
			return d
		}
		if t.kind == cArray || t.kind == cFunction {
			p.fail(inner.At, "unsupported atomic type")
			return d
		}
		d = p.typeDeclaration(t, inner.At)
		if d.atomic != 0 || d.readOnly || d.volatile || d.typ == Void && d.tag == "" {
			p.fail(s.At, "expected unqualified object type in _Atomic")
		}
		d.atomic = atomicObject
	case operand.Alias.Text != "":
		alias, ok := p.typedefName(operand.Alias)
		if !ok {
			p.fail(operand.Alias, "unknown typedef %q", operand.Alias.Text)
			return d
		}
		p.applyAlias(&d, alias)
	case operand.Defined:
		// Type and value checks may visit the same inline definition.
		if prior, ok := p.definitions[s]; ok {
			return prior
		}
		if len(s.Keywords) == 0 {
			p.fail(s.At, "expected tag")
			return d
		}
		if s.Keywords[0].Text == "enum" {
			d = p.enumSpec(s)
		} else {
			d = p.recordSpec(s)
		}
	case len(s.Keywords) == 0:
		p.fail(s.At, "unsupported type specifier")
	default:
		first := s.Keywords[0]
		switch first.Text {
		case "struct", "union":
			d.tag = p.recordTag(operand.Tag, false)
			d.fields = p.tags[d.tag]
			if len(d.fields) == 0 {
				d.fields = []field{{union: first.Text == "union"}}
				p.tags[d.tag] = d.fields
			}
			if d.fields[0].union != (first.Text == "union") {
				p.fail(operand.Tag, "unknown %s tag %q", first.Text, d.tag)
			}
		case "enum":
			d = p.enumType(operand.Tag)
		case "float":
			d.typ = Float
		case "__float24":
			d.typ = Float24
		case "void":
			d.typ = Void
		case "_Bool", "bool":
			d.typ, d.boolean = Byte, true
		default:
			d.typ = p.numericType(s.Keywords, s.At, &d.source)
		}
	}
	for _, q := range s.Qualifiers {
		switch q.Text {
		case "restrict":
			d.restricted = true
			if d.stored == 0 {
				p.fail(q, "expected identifier, found %q", q.Text)
			}
		case "const":
			d.readOnly = true
		case "volatile":
			d.volatile = true
		case "_Atomic":
			d.atomic = atomicObject
		}
	}
	d.ctype = d.sourceType().qualified(d.readOnly, d.volatile, d.restricted, d.atomic)
	if operand.Defined && !p.failed {
		if p.definitions == nil {
			p.definitions = make(map[*parse.Specifiers]declaration)
		}
		p.definitions[s] = d
	}
	return d
}

func (p *frontend) namedType(n *parse.TypeName) *sourceType {
	if n == nil {
		return nil
	}
	d := p.resolveSpec(&n.Specifiers)
	if p.failed {
		return nil
	}
	root := p.resolveConstructors(p.deriveType(d.sourceType(), n.Abstract))
	if p.failed {
		return nil
	}
	if len(d.effects) > 0 {
		v := *root
		v.effects = d.effects
		root = &v
	}
	return root
}

func pointerSpec(op parse.Operator) (pointerKind, atomicKind) {
	var c, v bool
	var extra pointerKind
	var atomic atomicKind
	for _, q := range op.Qualifiers {
		switch q.Text {
		case "restrict":
			extra = restrictPointer
		case "const":
			c = true
		case "volatile":
			v = true
		case "_Atomic":
			atomic = atomicObject
		}
	}
	return pointerQualifiers(c, v) | extra, atomic
}

func (p *frontend) applyAlias(d *declaration, alias declaration) {
	*d = alias
	d.alias = false
	d.name, d.pos = "", token{}
}

func (p *frontend) completeTags(t *sourceType) *sourceType {
	if t == nil {
		return nil
	}
	v := *t
	if t.kind == cRecord && incompleteFields(t.record.fields) {
		v.record.fields = p.tags[t.record.tag]
		return &v
	}
	if v.element = p.completeTags(t.element); v.element != t.element {
		return &v
	}
	return t
}
