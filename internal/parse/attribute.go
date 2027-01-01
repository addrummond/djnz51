package parse

type Attribute struct {
	Namespace, Name Token
	Args            []*Expr
	Tokens          []BalancedToken
	Parenthesized   bool
}

func (a Attribute) private() bool { return a.Namespace.Text == "djnz51" && a.Name.Text == "private" }

func (p *Parser) attributeStart() bool {
	return p.Peek().Text == "[" && len(p.Tokens) > 1 && p.Tokens[1].Text == "["
}

// Declaration-only attributes must not silently disappear on a declarator.
func (p *Parser) attributes() []Attribute {
	attrs := p.declarationAttributes()
	for _, a := range attrs {
		if a.Namespace.Text == "djnz51" && a.Name.Text == "extended_inline" {
			p.fail(a.Name, "extended_inline must precede the inline definition")
		}
		if a.private() {
			p.fail(a.Name, "private requires a file-scope function declaration")
		}
	}
	return attrs
}

func (p *Parser) declarationAttributes() []Attribute {
	var list []Attribute
	for p.attributeStart() {
		p.Tokens = p.Tokens[2:]
		for p.Message == "" && p.Peek().Text != "]" {
			if p.take(",") {
				continue
			}
			a := Attribute{Name: p.ident()}
			if p.take(":") {
				p.expect(":")
				a.Namespace, a.Name = a.Name, p.ident()
			}
			a.Parenthesized = p.take("(")
			if a.Parenthesized && a.Namespace.Text != "djnz51" {
				a.Tokens = p.balancedTokens(")")
			} else if a.Parenthesized && !p.take(")") {
				for p.Message == "" {
					a.Args = append(a.Args, p.requiredExpression(AssignBP))
					if !p.take(",") {
						break
					}
				}
				p.expect(")")
			}
			list = append(list, a)
			if !p.take(",") {
				break
			}
		}
		if !p.take("]") || !p.take("]") {
			p.fail(p.Peek(), "expected djnz51 attribute closing brackets")
		}
	}
	return list
}

// An implementation-defined attribute can have its own grammar. Preserve
// arbitrary balanced token trees without interpreting them as C expressions.
type BalancedToken struct {
	At       Token
	Children []BalancedToken
	End      Token
}

func (p *Parser) balancedTokens(close string) []BalancedToken {
	if !p.enter() {
		return nil
	}
	defer p.leave()
	var nodes []BalancedToken
	for p.Message == "" && !p.take(close) {
		t := p.Peek()
		var end string
		switch t.Text {
		case "(":
			end = ")"
		case "[":
			end = "]"
		case "{":
			end = "}"
		case "", ")", "]", "}":
			p.fail(t, "expected %q in attribute", close)
			return nil
		}
		p.Tokens = p.Tokens[1:]
		n := BalancedToken{At: t, End: t}
		if end != "" {
			start := p.Tokens
			n.Children = p.balancedTokens(end)
			if p.Message != "" {
				return nil
			}
			n.End = start[len(start)-len(p.Tokens)-1]
		}
		nodes = append(nodes, n)
	}
	return nodes
}
