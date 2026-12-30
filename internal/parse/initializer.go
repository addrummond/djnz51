package parse

// Braces and designators are syntax. Neither the destination layout nor the
// number of omitted elements is known to the syntax reader.
type Initializer struct {
	At    Token
	List  bool
	Items []InitializerItem
	Expr  *Expr
}
type InitializerItem struct {
	At    Token
	Path  []Designator
	Value *Initializer
}
type Designator struct {
	At    Token
	Index *Expr
}

func (p *Parser) Initializer() *Initializer {
	if p.depth >= 512 {
		p.fail(p.Peek(), "nesting too deep")
		return nil
	}
	p.depth++
	defer func() { p.depth-- }()
	if p.Message != "" {
		return nil
	}
	n := &Initializer{At: p.Peek(), List: p.take("{")}
	if n.List {
		for p.Message == "" && !p.take("}") {
			item := InitializerItem{At: p.Peek()}
			for p.Message == "" {
				if p.take(".") {
					item.Path = append(item.Path, Designator{At: p.ident()})
				} else if p.take("[") {
					idx := p.Expression(AssignBP)
					if idx == nil {
						p.fail(p.Peek(), "expected array designator")
						return nil
					}
					item.Path = append(item.Path, Designator{At: p.Peek(), Index: idx})
					p.expect("]")
				} else {
					break
				}
			}
			if len(item.Path) != 0 {
				p.expect("=")
			}
			item.Value = p.Initializer()
			n.Items = append(n.Items, item)
			if !p.take(",") {
				p.expect("}")
				break
			}
		}
	} else {
		n.Expr = p.Expression(AssignBP)
		if n.Expr == nil {
			if n.At.Text == "_Generic" {
				p.fail(n.At, "empty or malformed generic expression")
			} else {
				p.fail(p.Peek(), "expected identifier, found %q", p.Peek().Text)
			}
			return nil
		}
	}
	if p.Message != "" {
		return nil
	}
	return n
}
