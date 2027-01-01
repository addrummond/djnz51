package parse

// Specifiers groups the parts of a declaration shared by all its declarators.
// Keywords retain their individual positions for constraint diagnostics.
type Specifiers struct {
	At                                       Token
	Storage, Functions, Qualifiers, Keywords []Token
	Sequence                                 []Specifier
	Typedef, Inferred                        bool
	Attributes                               []Attribute
	Alignments                               []Operand
}

type SpecifierKind uint8

const (
	TypeSpecifier SpecifierKind = iota
	StorageSpecifier
	FunctionSpecifier
	TypeQualifier
	AlignmentSpecifier
	AttributeSpecifier
)

// Specifier retains source order even when a declaration contains multiple
// mutually exclusive types. Each type operand belongs to its occurrence.
type Specifier struct {
	At      Token
	Kind    SpecifierKind
	Operand *TypeOperand
}
type TypeOperand struct {
	Alias, Tag  Token
	Defined     bool
	Members     []*Declaration
	Enumerators []Enumerator
	Underlying  *Specifiers
	Atomic      *TypeName
	BitWidth    *Expr
	Typeof      *Operand
}

func (s *Specifiers) Operand() *TypeOperand {
	for _, v := range s.Sequence {
		if v.Operand != nil {
			return v.Operand
		}
	}
	return &TypeOperand{}
}

// An operand of typeof or alignas is either a type name or an expression.
type Operand struct {
	At   Token
	Type *TypeName
	Expr *Expr
}

type TypeName struct {
	Specifiers
	Abstract *Declarator
}

func (p *Parser) typeName() *TypeName {
	if !p.enter() {
		return nil
	}
	defer p.leave()

	n := new(TypeName)
	p.specifiers(&n.Specifiers, false)
	n.Abstract = p.Declarator(Abstract)

	return n
}

func (p *Parser) operand(at Token, min int) Operand {
	a := Operand{At: at}
	p.expect("(")
	if p.typeStart(p.Peek()) {
		a.Type = p.typeName()
	} else {
		a.Expr = p.requiredExpression(min)
	}
	p.expect(")")
	return a
}

func (p *Parser) requiredExpression(min int) *Expr {
	t := p.Peek()
	x := p.Expression(min)
	if x == nil {
		p.fail(t, "expected expression")
	}
	return x
}

func (p *Parser) specifiers(d *Specifiers, declaration bool) {
	if !p.enter() {
		return
	}
	defer p.leave()
	d.At = p.Peek()
	haveType := false
	for p.Message == "" {
		t := p.Peek()
		add := func(kind SpecifierKind, operand *TypeOperand) {
			d.Sequence = append(d.Sequence, Specifier{t, kind, operand})
		}
		switch t.Text {
		case "typedef", "extern", "static", "auto", "register", "_Thread_local", "thread_local", "constexpr":
			if !declaration {
				p.fail(t, "unexpected storage class in type name")
				return
			}
			if t.Text == "typedef" {
				d.Typedef = true
			}
			add(StorageSpecifier, nil)
			d.Storage = append(d.Storage, t)
		case "inline", "_Noreturn":
			if !declaration {
				p.fail(t, "unexpected function specifier in type name")
				return
			}
			add(FunctionSpecifier, nil)
			d.Functions = append(d.Functions, t)
		case "const", "volatile", "restrict":
			add(TypeQualifier, nil)
			d.Qualifiers = append(d.Qualifiers, t)
		case "_Alignas", "alignas":
			add(AlignmentSpecifier, nil)
			p.take(t.Text)
			d.Alignments = append(d.Alignments, p.operand(t, selectBP))
			continue
		case "_Atomic":
			p.take(t.Text)
			if p.take("(") {
				add(TypeSpecifier, &TypeOperand{Atomic: p.typeName()})
				p.expect(")")
				haveType = true
			} else {
				add(TypeQualifier, nil)
				d.Qualifiers = append(d.Qualifiers, t)
			}
			continue
		case "_BitInt":
			p.take(t.Text)
			d.Keywords = append(d.Keywords, t)
			p.expect("(")
			add(TypeSpecifier, &TypeOperand{BitWidth: p.requiredExpression(selectBP)})
			p.expect(")")
			haveType = true
			continue
		case "typeof", "typeof_unqual":
			p.take(t.Text)
			operand := p.operand(t, CommaBP)
			add(TypeSpecifier, &TypeOperand{Typeof: &operand})
			haveType = true
			continue
		case "struct", "union", "enum":
			p.take(t.Text)
			d.Keywords = append(d.Keywords, t)
			op := new(TypeOperand)
			add(TypeSpecifier, op)
			p.tag(op, t, d)
			haveType = true
			continue
		default:
			if p.attributeStart() {
				if declaration {
					d.addAttributes(p.declarationAttributes())
				} else {
					d.addAttributes(p.attributes())
				}
				continue
			}
			if !p.typeStart(t) || haveType && t.Identifier() {
				if !haveType && declaration {
					for _, storage := range d.Storage {
						if storage.Text == "auto" {
							d.Inferred = true
							return
						}
					}
				}
				if !haveType {
					p.fail(t, "unsupported declaration starting with %q, expected type specifier", t.Text)
				}
				return
			}
			if t.Identifier() {
				add(TypeSpecifier, &TypeOperand{Alias: t})
			} else {
				add(TypeSpecifier, nil)
				d.Keywords = append(d.Keywords, t)
			}
			haveType = true
			p.Tokens = p.Tokens[1:]
			continue
		}
		p.Tokens = p.Tokens[1:]
	}
}

func (p *Parser) tag(d *TypeOperand, t Token, spec *Specifiers) {
	spec.addAttributes(p.attributes())
	if p.Peek().Identifier() {
		d.Tag = p.ident()
	}
	// A colon before a width expression belongs to an unnamed bit-field.
	if t.Text == "enum" && len(p.Tokens) > 1 && p.typeStart(p.Tokens[1]) && p.take(":") {
		d.Underlying = new(Specifiers)
		p.specifiers(d.Underlying, false)
	}
	if !p.take("{") {
		if d.Tag.Text == "" {
			p.fail(t, "expected tag or definition")
		}
		return
	}
	d.Defined = true
	if t.Text != "enum" {
		for p.Message == "" && !p.take("}") {
			d.Members = append(d.Members, p.declaration(Member))
		}
		return
	}
	for p.Message == "" {
		e := Enumerator{Name: p.ident(), Attributes: p.attributes()}
		if p.take("=") {
			e.Value = p.requiredExpression(selectBP)
		}
		p.bind(e.Name, false)
		d.Enumerators = append(d.Enumerators, e)
		if !p.take(",") || p.Peek().Text == "}" {
			break
		}
	}
	p.expect("}")
}

// TypeSpecifiers consumes the specifier-qualifier list of a type name.
func (p *Parser) TypeSpecifiers() *Specifiers {
	s := new(Specifiers)
	p.specifiers(s, false)
	return s
}

func (s *Specifiers) addAttributes(attrs []Attribute) {
	for _, a := range attrs {
		s.Sequence = append(s.Sequence, Specifier{At: a.Name, Kind: AttributeSpecifier})
	}
	s.Attributes = append(s.Attributes, attrs...)
}
