package ir

import (
	"maps"

	"github.com/addrummond/djnz51/internal/parse"
)

// Keep C identities that share the same arithmetic representation.
type sourceKind uint8

const (
	plainChar sourceKind = iota + 1
	shortInt
)

// Only the outermost qualifiers disappear during lvalue conversion.
func unqualifiedValue(t *sourceType) *sourceType {
	if t == nil {
		return nil
	}
	v := *t.decay()
	v.atomic, v.qualifiers = 0, 0
	return &v
}

type operandUse uint8

const (
	valueOperand operandUse = iota
	sizeOperand
	typeofOperand
	addressOperand
)

// Unevaluated expressions must not allocate literals, register callback
// targets or mark objects address-taken. Preserve source types here, even
// when different C types share the same arithmetic representation.
func (p *frontend) operandType(s *parse.Expr, depth int) *sourceType {
	return p.operandTypeFor(s, depth, valueOperand)
}

func addressForm(s *parse.Expr) bool {
	switch s.Kind {
	case parse.ExprName, parse.ExprMember, parse.ExprGeneric, parse.ExprString, parse.ExprCompound, parse.ExprIndex:
		return true
	case parse.ExprPrefix:
		return s.At.Text == "*"
	}
	return false
}

// A generic selection preserves the selected expression's category,
// including restrictions on applying sizeof or taking its address.
func (p *frontend) operandTypeFor(s *parse.Expr, depth int, use operandUse) *sourceType {
	if s == nil || depth >= 512 || p.failed {
		return nil
	}
	if use == addressOperand && !addressForm(s) {
		p.fail(s.At, "address requires an lvalue or function designator")
		return nil
	}
	switch s.Kind {
	case parse.ExprName:
		if use == addressOperand {
			owner, k := p.parameter(s.At.Text)
			if owner != nil {
				if owner.signature.formalType(k).register {
					p.fail(s.At, "cannot take address of register object")
					return nil
				}
			} else if d, ok := p.lookup(s.At); ok {
				if d.register {
					p.fail(s.At, "cannot take address of register object")
					return nil
				}
				if d.enumerator {
					p.fail(s.At, "cannot take address of enumerator")
					return nil
				}
			}
		}
		t := p.sourceName(s.At)
		if t == nil {
			p.fail(s.At, "undeclared object %q", s.At.Text)
		}
		return t
	case parse.ExprCompound:
		if l := p.compoundPlan(s); l != nil {
			return l.object.sourceType()
		}
		return nil
	case parse.ExprString:
		return p.decodeString(s).declaration().sourceType()
	case parse.ExprGeneric:
		if a := p.selectAssociation(s, depth+1); a != nil {
			defer p.enterSelection(a)()
			return p.operandTypeFor(a.Value, depth+1, use)
		}
		return nil
	case parse.ExprVAArg:
		return p.namedType(s.TypeName)
	case parse.ExprPrefix:
		if s.At.Text == "&" {
			// Let the expression checker cancel &* before testing the pointee.
			if s.Left.Kind == parse.ExprPrefix && s.Left.At.Text == "*" {
				break
			}
			if t := p.operandTypeFor(s.Left, depth+1, addressOperand); t != nil {
				return t.pointer()
			}
			return nil
		}
	case parse.ExprMember:
		baseUse := valueOperand
		if use == addressOperand && s.At.Text == "." {
			baseUse = addressOperand
		}
		t := p.operandTypeFor(s.Left, depth+1, baseUse)
		if t != nil && s.At.Text == "->" {
			t = t.decay()
			if t.kind != cPointer {
				return nil
			}
			t = t.element
		}
		if t != nil && t.kind == cRecord {
			if use != valueOperand {
				if m, ok := t.record.layout().resolveMember(s.Member.Text); ok && m.typ.kind == cScalar {
					if t.record.fields[m.first].bits.width != 0 {
						if use == typeofOperand {
							p.fail(s.At, "typeof cannot designate a bit-field")
						} else if use == sizeOperand {
							p.fail(s.At, "sizeof bit-field is unsupported")
						} else {
							p.fail(s.At, "cannot take address of bit-field")
						}
						return nil
					}
				}
			}
			return p.memberType(t, s.Member.Text)
		}
		return nil
	}
	x := p.checkExpression(s, depth+1)
	if x == nil && !p.failed {
		if r := p.checkRecord(s, depth+1); r != nil {
			return &sourceType{kind: cRecord, record: r.object.recordType(), qualifiers: pointerQualifiers(r.object.readOnly, r.object.volatile)}
		}
	}
	if x == nil {
		return nil
	}
	return x.ctype
}

func hasDefinition(n parse.Node) bool {
	found := false
	parse.Inspect(n, func(n parse.Node) bool {
		if s, ok := n.(*parse.Specifiers); ok && s.Operand().Defined {
			found = true
		}
		return !found
	})
	return found
}

// Later arms can shadow an outer name used by the selected expression.
// Retain the block bindings only when a later arm introduces declarations.
type genericSelection struct {
	*parse.Association
	checked *checkedExpr
	names   map[string]declaration
	records map[string]string
	enums   map[string]*enumTag
}

func (p *frontend) captureSelection(g *genericSelection, later []parse.Association) {
	n := len(p.scopes)
	if n > 0 {
		for i := range later {
			if hasDefinition(&later[i]) {
				g.names = maps.Clone(p.scopes[n-1])
				g.records = maps.Clone(p.recordTags[n-1])
				g.enums = maps.Clone(p.enumTags[n])
				break
			}
		}
	}
}

func (p *frontend) enterSelection(g *genericSelection) func() {
	if g.names == nil {
		return func() {}
	}
	n := len(p.scopes)
	names, records, enums := p.scopes[n-1], p.recordTags[n-1], p.enumTags[n]
	p.scopes[n-1], p.recordTags[n-1], p.enumTags[n] = g.names, g.records, g.enums
	return func() { p.scopes[n-1], p.recordTags[n-1], p.enumTags[n] = names, records, enums }
}

func (p *frontend) selectAssociation(s *parse.Expr, depth int) *genericSelection {
	if depth >= 512 {
		p.fail(s.At, "nesting too deep")
		return nil
	}
	if a := p.selections[s]; a != nil {
		return a
	}
	key := unqualifiedValue(p.operandType(s.Left, depth+1))
	if key == nil {
		p.fail(s.At, "invalid generic controlling expression")
		return nil
	}
	var chosen, fallback *genericSelection
	var seen []*sourceType
	for i := range s.Arms {
		a := &s.Arms[i]
		var candidate *genericSelection
		if a.TypeName == nil {
			if fallback != nil {
				p.fail(a.At, "duplicate default generic association")
				return nil
			}
			fallback = &genericSelection{Association: a}
			if chosen == nil {
				candidate = fallback
			}
		} else {
			t := p.namedType(a.TypeName)
			if t != nil && t.variablyModified() {
				p.fail(a.At, "variably modified generic association type")
				return nil
			}
			if !completeObject(t) {
				p.fail(a.At, "expected complete generic association type")
				return nil
			}
			for _, prev := range seen {
				if t.compatible(prev) {
					p.fail(a.At, "duplicate compatible generic association")
					return nil
				}
			}
			seen = append(seen, t)
			if t.compatible(key) {
				if chosen != nil {
					p.fail(a.At, "multiple matching generic associations")
					return nil
				}
				chosen = &genericSelection{Association: a}
				candidate = chosen
			}
		}
		// A declaration in any association is visible to subsequent
		// types and expressions, even if this value is never evaluated.
		if candidate != nil && hasDefinition(a.Value) {
			// A declaration can even hide a name earlier in its own arm.
			// Keep the resolved expression so lowering uses the first binding.
			candidate.checked = p.checkExpression(a.Value, depth+1)
		}
		if (candidate == nil || candidate.checked == nil) && p.operandType(a.Value, depth+1) == nil {
			p.fail(a.At, "invalid generic association expression")
			return nil
		}
		if candidate != nil {
			p.captureSelection(candidate, s.Arms[i+1:])
		}
	}
	if chosen == nil {
		chosen = fallback
	}
	if chosen == nil {
		p.fail(s.At, "no matching generic association")
		return nil
	}
	if p.selections == nil {
		p.selections = make(map[*parse.Expr]*genericSelection)
	}
	p.selections[s] = chosen
	return chosen
}
