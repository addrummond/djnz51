package parse

// The expression grammar has no knowledge of object storage, parameter
// representation or IR. A typedef lookup disambiguates casts from groups.
type ExprKind uint8

const (
	ExprName ExprKind = iota
	ExprLiteral
	ExprPrefix
	ExprPostfix
	ExprBinary
	ExprAssign
	ExprSelect
	ExprComma
	ExprIndex
	ExprMember
	ExprCall
	ExprCast
	ExprGeneric
	ExprString
	ExprSize
	ExprCompound
	ExprVAArg
)

// Expr is an expression tree. At is the operator or leaf token. Unary
// operators use Left. Binary and subscript expressions use Left
// and Right. A conditional uses Left, Middle and Right in source order.
// Calls keep the callee in Left and arguments in Args. For a generic
// selection Left is the controlling expression and Arms holds the choices.
// TypeName describes casts, compound literals and type operands of sizeof.
type Expr struct {
	Member              Token
	Grouped             bool    // parentheses make this a primary expression
	Storage             []Token // C23 compound literal storage classes
	Kind                ExprKind
	At                  Token
	Left, Middle, Right *Expr
	Args                []*Expr
	TypeName            *TypeName
	Strings             []Token
	Path                []Designator
	Arms                []Association
	Init                *Initializer
}

// Expression selects the outer production. Most grammar contexts require
// an assignment-expression, a conditional-expression or a full expression.
// Higher thresholds allow a client to read just one arithmetic operand.
func (p *Parser) Expression(min int) *Expr {
	if min < CommaBP || !p.enter() {
		return nil
	}
	defer p.leave()
	var x *Expr
	switch min {
	case CommaBP:
		x = p.commaExpression()
	case AssignBP:
		x = p.assignmentExpression()
	case selectBP:
		x = p.conditionalExpression()
	default:
		x = p.binaryExpression(min)
	}
	return x
}

func (p *Parser) commaExpression() *Expr {
	x := p.assignmentExpression()
	for x != nil && p.Peek().Text == "," {
		op := p.Peek()
		p.take(",")
		rhs := p.assignmentExpression()
		if rhs == nil {
			return nil
		}
		x = &Expr{Kind: ExprComma, At: op, Left: x, Right: rhs}
	}
	return x
}

// An assignment starts with a unary-expression. Parsing the left side
// once lets us distinguish a parenthesized conditional from a bare one.
func (p *Parser) assignmentExpression() *Expr {
	x := p.conditionalExpression()
	if x == nil || !assignmentOp(p.Peek().Text) {
		return x
	}
	op := p.Peek()
	if !x.Grouped && (x.Kind == ExprBinary || x.Kind == ExprSelect || x.Kind == ExprCast) {
		p.fail(op, "expected unary expression before assignment")
		return nil
	}
	p.take(op.Text)
	rhs := p.Expression(AssignBP)
	if rhs == nil {
		return nil
	}
	return &Expr{Kind: ExprAssign, At: op, Left: x, Right: rhs}
}

// The middle arm can contain a comma. The final arm recurses at the
// conditional level so a ? b : c ? d : e nests on the right.
func (p *Parser) conditionalExpression() *Expr {
	x := p.binaryExpression(orBP)
	op := p.Peek()
	if x == nil || !p.take("?") {
		return x
	}
	yes := p.Expression(CommaBP)
	if yes == nil || !p.take(":") {
		return nil
	}
	no := p.Expression(selectBP)
	if no == nil {
		return nil
	}
	return &Expr{Kind: ExprSelect, At: op, Left: x, Middle: yes, Right: no}
}

// The logical, bitwise, comparison, shift, additive and multiplicative
// productions all associate to the left. Recurse only for tighter operators.
func (p *Parser) binaryExpression(min int) *Expr {
	x := p.castExpression()
	for x != nil {
		op := p.Peek()
		bp := Binding(op.Text)
		if bp < min {
			break
		}
		p.take(op.Text)
		rhs := p.binaryExpression(bp + 1)
		if rhs == nil {
			return nil
		}
		x = &Expr{Kind: ExprBinary, At: op, Left: x, Right: rhs}
	}
	return x
}

func literalStorage(t Token) bool {
	switch t.Text {
	case "static", "_Thread_local", "thread_local", "register", "constexpr":
		return true
	}
	return false
}

// A type in parentheses starts either a cast or a compound literal. The
// latter participates in postfix operations before any enclosing prefix.
func (p *Parser) castExpression() *Expr {
	start := p.Tokens
	if p.Peek().Text != "(" || len(start) < 2 || !(p.typeStart(start[1]) || literalStorage(start[1])) {
		return p.unaryExpression()
	}
	p.take("(")
	x := &Expr{Kind: ExprCast, At: start[0]}
	for literalStorage(p.Peek()) {
		x.Storage = append(x.Storage, p.Peek())
		p.Tokens = p.Tokens[1:]
	}
	x.TypeName = p.typeName()
	p.expect(")")
	if p.Message != "" {
		return nil
	}
	if p.Peek().Text == "{" {
		x.Kind = ExprCompound
		x.Init = p.Initializer()
		if x.Init == nil {
			return nil
		}
		return p.postfixExpression(x)
	}
	if len(x.Storage) != 0 {
		p.fail(p.Peek(), "expected compound literal initializer")
		return nil
	}
	x.Left = p.Expression(AndBP + UnaryPrecedence)
	if x.Left == nil {
		return nil
	}
	return x
}

func (p *Parser) unaryExpression() *Expr {
	at := p.Peek()
	switch at.Text {
	case "sizeof", "alignof", "_Alignof":
		p.take(at.Text)
		return p.sizeExpression(at)
	case "*", "&", "++", "--", "+", "-", "!", "~":
		p.take(at.Text)
		a := p.Expression(AndBP + UnaryPrecedence)
		if a == nil {
			return nil
		}
		if (at.Text == "++" || at.Text == "--") && a.Kind == ExprCast && !a.Grouped {
			p.fail(at, "expected unary expression")
			return nil
		}
		return &Expr{Kind: ExprPrefix, At: at, Left: a}
	}
	x := p.primary()
	if x == nil {
		return nil
	}
	return p.postfixExpression(x)
}

func (p *Parser) sizeExpression(at Token) *Expr {
	x := &Expr{Kind: ExprSize, At: at}
	start := p.Tokens
	if p.Peek().Text == "(" && len(start) > 1 && p.typeStart(start[1]) {
		p.take("(")
		x.TypeName = p.typeName()
		p.expect(")")
		if p.Message != "" {
			return nil
		}
		if p.Peek().Text != "{" || at.Text != "sizeof" {
			return x
		}
		// sizeof (T){...}.member has an expression operand. Keep the parsed
		// type and continue through the postfix grammar.
		lit := &Expr{Kind: ExprCompound, At: start[0], TypeName: x.TypeName, Init: p.Initializer()}
		if lit.Init == nil {
			return nil
		}
		x.TypeName = nil
		x.Left = p.postfixExpression(lit)
	} else {
		if at.Text != "sizeof" {
			p.fail(at, "expected parenthesized type name")
			return nil
		}
		x.Left = p.Expression(AndBP + UnaryPrecedence)
	}
	if x.Left == nil {
		return nil
	}
	return x
}

func (r *Parser) primary() *Expr {
	start := r.Tokens
	at := r.Peek()
	if at.Text == "" {
		return nil
	}
	r.Tokens = r.Tokens[1:]
	x := &Expr{At: at}
	switch at.Text {
	case "_Generic":
		if !r.Selection(x) {
			return nil
		}
	case "__djnz51_va_arg":
		x.Kind = ExprVAArg
		r.expect("(")
		x.Left = r.requiredExpression(AssignBP)
		r.expect(",")
		x.TypeName = r.typeName()
		r.expect(")")
		if r.Message != "" {
			return nil
		}
		return x
	case "__djnz51_offsetof":
		x.Kind = ExprSize
		r.expect("(")
		x.TypeName = r.typeName()
		r.expect(",")
		x.Path = append(x.Path, Designator{At: r.ident()})
		for r.Message == "" {
			t := r.Peek()
			if r.take(".") {
				x.Path = append(x.Path, Designator{At: r.ident()})
			} else if r.take("[") {
				x.Path = append(x.Path, Designator{At: t, Index: r.requiredExpression(CommaBP)})
				r.expect("]")
			} else {
				break
			}
		}
		r.expect(")")
		if r.Message != "" {
			return nil
		}
		return x

	case "(":
		x = r.Expression(CommaBP)
		if x == nil || !r.take(")") {
			return nil
		}
		x.Grouped = true
	default:
		if at.Text == "nullptr" {
			x.Kind = ExprLiteral
		} else if at.Text[0] == '"' {
			x.Kind = ExprString
			for len(r.Peek().Text) > 0 && r.Peek().Text[0] == '"' {
				r.Tokens = r.Tokens[1:]
			}
			x.Strings = append([]Token(nil), start[:len(start)-len(r.Tokens)]...)
		} else if at.Identifier() {
			x.Kind = ExprName
		} else if digit(at.Text[0]) || at.Text[0] == '.' || at.Text[0] == '\'' || at.Text == "true" || at.Text == "false" {
			x.Kind = ExprLiteral
		} else {
			r.Tokens = start
			return nil
		}
	}

	return x
}

func (r *Parser) postfixExpression(x *Expr) *Expr {
	for {
		at := r.Peek()
		n := &Expr{At: at, Left: x}
		switch at.Text {
		case "++", "--":
			n.Kind = ExprPostfix
			r.Tokens = r.Tokens[1:]
		case "[":
			r.Tokens = r.Tokens[1:]
			n.Kind, n.Right = ExprIndex, r.Expression(CommaBP)
			if n.Right == nil || !r.take("]") {
				return nil
			}
		case ".", "->":
			r.Tokens = r.Tokens[1:]
			if !r.Peek().Identifier() {
				return nil
			}
			n.Kind, n.Member = ExprMember, r.Peek()
			r.Tokens = r.Tokens[1:]
		case "(":
			n.Kind = ExprCall
			if !r.arguments(n) {
				return nil
			}
		default:
			return x
		}
		x = n
	}
}

// arguments consumes a parenthesized list of assignment expressions.
func (r *Parser) arguments(call *Expr) bool {
	if !r.take("(") {
		return false
	}
	if r.take(")") {
		return true
	}
	for {
		arg := r.Expression(AssignBP)
		if arg == nil {
			return false
		}
		call.Args = append(call.Args, arg)
		if !r.take(",") {
			return r.take(")")
		}
	}
}

type Association struct {
	At       Token
	TypeName *TypeName
	Value    *Expr
}

// Both control and Association values are assignment-expressions. A comma
// in a nested call or in the middle operand of ?: belongs to that expression.
func (r *Parser) Selection(x *Expr) bool {
	x.Kind = ExprGeneric
	if !r.take("(") {
		return false
	}
	x.Left = r.Expression(AssignBP)
	if x.Left == nil || !r.take(",") {
		return false
	}
	for {
		a := Association{At: r.Peek()}
		if !r.take("default") {
			a.TypeName = r.typeName()
			if r.Message != "" {
				return false
			}
		}
		if !r.take(":") {
			return false
		}
		a.Value = r.Expression(AssignBP)
		if a.Value == nil {
			return false
		}

		x.Arms = append(x.Arms, a)
		if !r.take(",") {
			return r.take(")")
		}
	}
}

func (p *Parser) strings() []Token {
	var out []Token
	for t := p.Peek(); len(t.Text) > 0 && t.Text[0] == '"'; t = p.Peek() {
		out = append(out, t)
		p.Tokens = p.Tokens[1:]
	}
	if len(out) == 0 {
		p.fail(p.Peek(), "expected string literal")
	}
	return out
}
