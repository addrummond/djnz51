package parse

type Context uint8

const (
	Named Context = iota
	Parameter
	Abstract
	Member
)

// Operators run from the declared name outwards. For (*p)[n] the
// pointer comes first. For *p[n] the array comes first.
type Declarator struct {
	Name       Token
	Attributes []Attribute
	Ops        []Operator
}

type OperatorKind uint8

const (
	PointerOp OperatorKind = iota + 1
	ArrayOp
	FunctionOp
)

type Operator struct {
	Kind         OperatorKind
	At           Token
	Bound        *Expr
	Identifiers  []Token // identifier list of an old-style definition
	Params       []*Declaration
	Variadic     bool
	Qualifiers   []Token
	Static, Star bool
	Attributes   []Attribute
}

func (p *Parser) Declarator(ctx Context) *Declarator {
	d := new(Declarator)
	p.derived(d, ctx)
	return d
}

func (p *Parser) derived(d *Declarator, ctx Context) {
	if !p.enter() {
		return
	}
	defer p.leave()
	t := p.Peek()
	if p.take("*") {
		op := Operator{Kind: PointerOp, At: t, Attributes: p.attributes()}
		op.Qualifiers = p.qualifiers()
		p.derived(d, ctx)
		d.Ops = append(d.Ops, op)
		return
	}
	if p.groupedDeclarator(ctx) {
		p.take("(")
		p.derived(d, ctx)
		p.expect(")")
	} else if ctx != Abstract && (t.Identifier() || ctx == Named || ctx == Member && t.Text != ":") {
		d.Name = p.ident()
		d.Attributes = p.attributes()
	}
	for p.Message == "" {
		op := Operator{At: p.Peek()}
		switch {
		case p.take("["):
			op.Kind = ArrayOp
			op.Static = p.take("static")
			op.Qualifiers = p.qualifiers()
			if !op.Static {
				op.Static = p.take("static")
			}
			if p.Peek().Text == "*" && len(p.Tokens) > 1 && p.Tokens[1].Text == "]" {
				op.Star = p.take("*")
			} else if p.Peek().Text != "]" {
				op.Bound = p.Expression(AssignBP)
				if op.Bound == nil {
					p.fail(p.Peek(), "expected integer array bound")
				}
			}
			if op.Static && op.Bound == nil {
				p.fail(op.At, "expected bound for static array parameter")
			}
			p.expect("]")
		case p.take("("):
			op.Kind = FunctionOp
			p.Parameters(&op)
			if len(op.Identifiers) > 0 && (ctx != Named || len(d.Ops) != 0) {
				p.fail(op.At, "identifier list requires a function definition")
			}
		default:
			return
		}
		op.Attributes = p.attributes()
		d.Ops = append(d.Ops, op)
	}
}

// Parameters consumes a parameter list after its opening parenthesis.
func (p *Parser) Parameters(op *Operator) {
	if p.take(")") {
		return
	}
	if t := p.Peek(); t.Identifier() && !p.declarationStart() {
		for {
			if p.typeStart(p.Peek()) {
				p.fail(p.Peek(), "typedef name in identifier list")
				return
			}
			op.Identifiers = append(op.Identifiers, p.ident())
			if p.Message != "" || !p.take(",") {
				break
			}
		}
		p.expect(")")
		return
	}
	p.push()
	defer p.pop()
	for p.Message == "" {
		if p.take("...") {
			op.Variadic = true
			break
		}
		param := p.declaration(Parameter)
		op.Params = append(op.Params, param)
		if !p.take(",") {
			break
		}
	}
	p.expect(")")
}

func (p *Parser) qualifiers() []Token {
	var out []Token
	for {
		t := p.Peek()
		switch t.Text {
		case "const", "restrict", "volatile", "_Atomic":
			out = append(out, t)
			p.Tokens = p.Tokens[1:]
		default:
			return out
		}
	}
}

// At the start of an abstract declarator, (T) is a parameter list if
// T names a type. C applies the same rule to a parameter declaration
// where T could otherwise be read as a parenthesized parameter name.
func (p *Parser) groupedDeclarator(ctx Context) bool {
	if p.Peek().Text != "(" {
		return false
	}
	if ctx == Named || ctx == Member || len(p.Tokens) < 2 {
		return true
	}
	next := p.Tokens[1]
	switch next.Text {
	case ")", "...", "register":
		return false
	case "[":
		return len(p.Tokens) < 3 || p.Tokens[2].Text != "["
	}
	return !p.typeStart(next)
}
