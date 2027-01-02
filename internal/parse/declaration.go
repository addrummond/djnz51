package parse

import "slices"

type Unit struct{ Declarations []*Declaration }

type Declaration struct {
	Specifiers
	AttributeOnly bool
	Invalid       string // diagnostic for a recovered declaration
	Message       []Token
	Declarators   []InitDeclarator
	Body          *Stmt
	Assertion     *Expr
}

type Enumerator struct {
	Name       Token
	Attributes []Attribute
	Value      *Expr
}

type InitDeclarator struct {
	// InlineTokens holds the common specifiers and this declarator, including
	// its initializer or function body. Sibling declarators are independent.
	InlineTokens []string
	*Declarator
	Init  *Initializer
	Width *Expr
}

// Unit parses a translation unit in source order so each typedef takes
// effect at its point of declaration.
func (p *Parser) Unit() *Unit {
	u := new(Unit)
	for p.Peek().Text != "" {
		start := p.Tokens
		d := p.Declaration()
		if p.Message != "" {
			d = &Declaration{Specifiers: Specifiers{At: p.Err}, Invalid: p.Message}
			p.Err, p.Message, p.expected = Token{}, "", ""
			p.synchronize(start)
		}
		u.Declarations = append(u.Declarations, d)
	}
	return u
}

func (p *Parser) Declaration() *Declaration { return p.declaration(Named) }

func (p *Parser) spellings(start []Token) []string {
	tokens := make([]string, len(start)-len(p.Tokens))
	for i := range tokens {
		tokens[i] = start[i].Text
		if raw, ok := p.raw[p.tokenCount-len(start)+i]; ok {
			tokens[i] = raw
		}
	}
	return tokens
}

func (p *Parser) declaration(ctx Context) *Declaration {
	first := p.Tokens
	d := new(Declaration)
	d.At = p.Peek()
	if !p.enter() {
		return d
	}
	defer p.leave()

	if ctx != Parameter && (p.take("_Static_assert") || p.take("static_assert")) {
		p.expect("(")
		d.Assertion = p.Expression(selectBP)
		if d.Assertion == nil {
			p.fail(p.Peek(), "expected assertion expression")
		}
		if p.take(",") {
			d.Message = p.strings()
		}
		p.expect(")")
		p.expect(";")
		return d
	}
	if p.attributeStart() {
		if ctx == Named {
			d.addAttributes(p.declarationAttributes())
		} else {
			d.addAttributes(p.attributes())
		}
		if ctx != Parameter && p.take(";") {
			d.AttributeOnly = true
			return d
		}
	}
	p.specifiers(&d.Specifiers, ctx != Member)
	if ctx != Parameter && p.take(";") {
		return d
	}
	var prefix []string
	for _, spec := range d.Functions {
		if spec.Text == "inline" {
			prefix = p.spellings(first)
			break
		}
	}
	for p.Message == "" {
		itemStart := p.Tokens
		item := InitDeclarator{Declarator: p.Declarator(ctx)}
		if ctx == Named && len(p.scopes) <= 1 && slices.ContainsFunc(d.Attributes, Attribute.private) {
			// Hide an outer typedef only in the declaring source file.
			if len(p.scopes) == 0 {
				p.push()
			}
			if p.private == nil {
				p.private = map[sourceName]bool{}
			}
			p.private[sourceName{item.Name.Source, item.Name.Text}] = true
		} else if ctx != Member {
			p.bind(item.Name, d.Typedef)
		}
		if ctx == Member && p.take(":") {
			item.Width = p.Expression(selectBP)
			if item.Width == nil {
				p.fail(p.Peek(), "expected bit-field width")
			}
		}
		if ctx == Named && p.take("=") {
			item.Init = p.Initializer()
		}
		d.Declarators = append(d.Declarators, item)
		if ctx == Parameter {
			return d
		}
		if ctx == Named && len(item.Ops) > 0 && len(item.Ops[0].Identifiers) > 0 {
			op := &item.Ops[0]
			p.push()
			for p.Message == "" && p.declarationStart() {
				param := p.Declaration()
				if param.Body != nil {
					p.fail(param.At, "expected parameter declaration")
				}
				op.Params = append(op.Params, param)
			}
			p.pop()
			if p.Peek().Text != "{" {
				p.fail(op.At, "identifier list requires a function definition")
				return d
			}
		}
		if ctx == Named && p.Peek().Text == "{" {
			if len(d.Declarators) != 1 || item.Init != nil {
				p.fail(item.Name, "function definition cannot share a declaration")
				return d
			}
			if len(item.Ops) == 0 || item.Ops[0].Kind != FunctionOp {
				p.fail(item.Name, "expected function declarator")
				return d
			}
			p.push()
			if len(item.Ops) > 0 {
				for _, param := range item.Ops[0].Params {
					// Enumerators in parameter types hide typedefs throughout
					// the body. Nested prototypes have their own scope.
					Inspect(param, func(n Node) bool {
						switch v := n.(type) {
						case *Operator:
							return v.Kind != FunctionOp
						case *Enumerator:
							p.bind(v.Name, false)
						}
						return true
					})
					for _, v := range param.Declarators {
						p.bind(v.Name, false)
					}
				}
			}
			start := p.Tokens
			d.Body = p.Statement(true)
			if d.Body != nil {
				d.Body.Lines = sourceLines(start[:len(start)-len(p.Tokens)])
			}
			p.pop()
		}
		if prefix != nil && p.Message == "" {
			d.Declarators[len(d.Declarators)-1].InlineTokens = append(prefix, p.spellings(itemStart)...)
		}
		if d.Body != nil {
			return d
		}
		if !p.take(",") {
			break
		}
	}
	p.expect(";")
	return d
}

type SourceLine struct {
	File string
	Line int
}

func sourceLines(tokens []Token) []SourceLine {
	var lines []SourceLine
	for _, t := range tokens {
		line := SourceLine{t.File, t.Line}
		if len(lines) == 0 || lines[len(lines)-1] != line {
			lines = append(lines, line)
		}
	}
	return lines
}
