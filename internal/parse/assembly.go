package parse

type Assembly struct {
	At              Token
	Volatile        bool
	Template        []Token
	Outputs, Inputs []AsmOperand
	Clobbers        [][]Token
}

type AsmOperand struct {
	Name       Token
	Constraint []Token
	Value      *Expr
}

func (p *Parser) assembly() *Assembly {
	a := &Assembly{At: p.ident(), Volatile: p.take("volatile")}
	p.expect("(")
	a.Template = p.strings()
	if p.take(":") {
		a.Outputs = p.operands()
	}
	if p.take(":") {
		a.Inputs = p.operands()
	}
	if p.take(":") && p.Peek().Text != ")" {
		for p.Message == "" {
			a.Clobbers = append(a.Clobbers, p.strings())
			if !p.take(",") {
				break
			}
		}
	}
	p.expect(")")
	return a
}

func (p *Parser) operands() []AsmOperand {
	if p.Peek().Text == ":" || p.Peek().Text == ")" {
		return nil
	}
	var args []AsmOperand
	for p.Message == "" {
		var o AsmOperand
		if p.take("[") {
			o.Name = p.ident()
			p.expect("]")
		}
		o.Constraint = p.strings()
		p.expect("(")
		o.Value = p.requiredExpression(CommaBP)
		p.expect(")")
		args = append(args, o)
		if !p.take(",") {
			break
		}
	}
	return args
}
