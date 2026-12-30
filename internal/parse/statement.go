package parse

// StmtKind distinguishes control flow, declarations and expression
// statements without a client having to inspect tokens.
type StmtKind string

const (
	StmtEmpty       StmtKind = ";"
	StmtBlock       StmtKind = "{"
	StmtDeclaration StmtKind = "declaration"
	StmtExpression  StmtKind = "expression"
	StmtAssembly    StmtKind = "assembly"
	StmtIf          StmtKind = "if"
	StmtSwitch      StmtKind = "switch"
	StmtWhile       StmtKind = "while"
	StmtDo          StmtKind = "do"
	StmtFor         StmtKind = "for"
	StmtLabel       StmtKind = "label"
	StmtCase        StmtKind = "case"
	StmtDefault     StmtKind = "default"
	StmtGoto        StmtKind = "goto"
	StmtContinue    StmtKind = "continue"
	StmtBreak       StmtKind = "break"
	StmtReturn      StmtKind = "return"
	StmtMetadata    StmtKind = "__djnz51_metadata"
	StmtRequire     StmtKind = "__djnz51_consteval_assert"
	StmtInvalid     StmtKind = "invalid"
)

// Stmt represents a statement or block item. A block owns Items in
// source order, including labels. A label outside a block owns its Body.
// If, switch and loops have Condition and Body. Only if has Otherwise.
// For adds Init and Step. Value contains a declaration, expression,
// assembly statement, return value, or case constant.
type Stmt struct {
	Attributes                   []Attribute
	At, End                      Token
	AssertionMessage             []Token
	Metadata                     *Metadata
	Target                       Token        // goto label
	Lines                        []SourceLine // source transitions, including punctuation
	Kind                         StmtKind
	Body, Otherwise              *Stmt
	Items                        []*Stmt
	Init, Condition, Step, Value Clause
}

type Metadata struct {
	Schema, Field []Token
	Values        [3]*Expr
}

type Clause struct {
	Err      Token
	Message  string
	Assembly *Assembly
	At       Token
	Empty    bool
	End      Token
	Expr     *Expr
	Decl     *Declaration
}

// A delimiter in a call, initializer, subscript or the middle operand of
// a conditional cannot end the containing clause.
func (r *Parser) clause(stop string) (c Clause) {
	before := r.Tokens
	defer func() {
		if used := len(before) - len(r.Tokens); used > 0 {
			c.End = before[used-1]
		}
	}()
	start := r.Tokens
	if len(start) == 0 {
		r.expect(stop)
		return Clause{}
	}
	if stop == ";" && r.Peek().Text == "__asm__" {
		q := *r
		a := q.assembly()
		q.expect(stop)
		if q.Message == "" {
			*r = q
			return Clause{At: start[0], Assembly: a}
		}
	}
	if r.take(stop) {
		return Clause{At: start[0], Empty: true}
	}
	q := *r
	min := CommaBP
	if stop == ":" {
		min = selectBP
	}
	if x := q.Expression(min); x != nil && q.take(stop) {
		r.Tokens = q.Tokens
		return Clause{At: start[0], Expr: x}
	}
	if q.Message == "" {
		q.fail(q.Peek(), "expected identifier or expression before %q", stop)
	}
	// Synchronize at a delimiter at the original nesting depth.
	level, ternary := 0, 0
	for r.Message == "" {
		t := r.Peek()
		if t.Text == "" || level == 0 && (t.Text == stop && ternary == 0 || t.Text == "}") {
			r.expect(stop)
			break
		}
		switch t.Text {
		case "{", "(", "[":
			level++
		case "}", ")", "]":
			level--
		case "?":
			if level == 0 && stop == ":" {
				ternary++
			}
		case ":":
			if level == 0 && ternary > 0 {
				ternary--
			}
		}
		r.Tokens = r.Tokens[1:]
	}
	return Clause{At: start[0], Err: q.Err, Message: q.Message}
}

func (r *Parser) required(stop string) Clause {
	if r.Peek().Text == stop {
		r.fail(r.Peek(), "expected expression")
	}
	return r.clause(stop)
}

func (r *Parser) declarationStart() bool {
	t := r.Peek()
	switch t.Text {
	case "inline", "_Noreturn", "alignas", "thread_local", "_Thread_local", "constexpr", "typedef", "register", "auto", "extern", "static", "_Alignas", "_Static_assert", "static_assert", "[":
		return true
	default:
		return r.typeStart(t)
	}
}

func (r *Parser) item() Clause {
	if !r.declarationStart() {
		return r.clause(";")
	}
	t := r.Peek()
	q := *r
	// Keep new bindings private until the declaration succeeds.
	q.push()
	d := q.Declaration()
	if q.Message != "" || d.Body != nil {
		if q.Message == "" {
			q.fail(t, "unexpected function definition")
		}
		// A complete declaration followed immediately by another item
		// usually indicates an omitted semicolon. Preserve the next item.
		if q.expected == ";" && len(q.Tokens) < len(r.Tokens) && q.Err.Identifier() {
			r.Tokens = q.Tokens
			return Clause{At: t, Err: q.Err, Message: q.Message, Decl: d}
		} else {
			r.clause(";")
		}
		return Clause{At: t, Err: q.Err, Message: q.Message}
	}
	c := Clause{At: r.Peek(), Decl: d}
	r.Tokens = q.Tokens
	for name, alias := range q.scopes[len(q.scopes)-1] {
		r.bind(Token{Text: name}, alias)
	}
	return c
}

func (r *Parser) Statement(inBlock bool) *Stmt {
	start, t := r.Tokens, r.Peek()
	if r.Message != "" {
		return nil
	}
	if r.depth >= 512 {
		r.Err, r.Message = t, "nesting too deep"
		return nil
	}
	r.depth++
	defer func() { r.depth-- }()
	var attrs []Attribute
	if r.attributeStart() {
		attrs = r.attributes()
		if r.Message != "" {
			return nil
		}
		start, t = r.Tokens, r.Peek()
	}
	n := &Stmt{At: t, Kind: StmtKind(t.Text), Attributes: attrs}
	if t.Text == "" || t.Text == "}" {
		r.Err, r.Message = t, "expected statement"
		return nil
	}
	r.Tokens = r.Tokens[1:]
	// Each controlled substatement has its own scope, even without braces.
	if !inBlock && t.Text != "{" {
		r.push()
		defer r.pop()
	}
	switch t.Text {
	case "{":
		r.push()
		defer r.pop()
		for r.Peek().Text != "" && r.Peek().Text != "}" {
			n.Items = append(n.Items, r.Statement(true))
		}
		r.expect("}")
	case "if", "switch", "for", "while":
		r.push()
		defer r.pop()
		r.expect("(")
		if t.Text == "for" {
			n.Init = r.item()
			n.Condition = r.clause(";")
			n.Step = r.clause(")")
		} else {
			n.Condition = r.required(")")
		}
		n.Body = r.Statement(false)
		if t.Text == "if" && r.Peek().Text == "else" {
			r.Tokens = r.Tokens[1:]
			n.Otherwise = r.Statement(false)
		}
	case "do":
		r.push()
		defer r.pop()
		n.Body = r.Statement(false)
		r.expect("while")
		r.expect("(")
		n.Condition = r.required(")")
		r.expect(";")
	case ";":
	case "case":
		n.Value = r.required(":")
	case "default":
		r.expect(":")
	case "goto":
		n.Target = r.ident()
		r.expect(";")
	case "break", "continue":
		r.expect(";")
	case "__djnz51_metadata":
		r.expect("(")
		m := &Metadata{Schema: r.strings()}
		n.Metadata = m
		for k := range m.Values {
			r.expect(",")
			if k == 2 {
				m.Field = r.strings()
				r.expect(",")
			}
			m.Values[k] = r.requiredExpression(AssignBP)
		}
		r.expect(")")
		r.expect(";")
	case "__djnz51_consteval_assert":
		r.expect("(")
		n.Value = Clause{At: r.Peek()}
		n.Value.Expr = r.requiredExpression(AssignBP)
		n.Value.End = r.Peek()
		if r.take(",") {
			n.AssertionMessage = r.strings()
		}
		r.expect(")")
		r.expect(";")
	case "return":
		n.Value = r.clause(";")
	default:
		if t.Identifier() && r.Peek().Text == ":" {
			n.Kind = StmtLabel
			r.Tokens = r.Tokens[1:]
		} else {
			n.Kind = StmtExpression
			r.Tokens = start
			if !inBlock && r.declarationStart() {
				r.fail(t, "expected statement or identifier, found declaration")
				return n
			}
			n.Value = r.item()
			switch {
			case n.Value.Message != "":
				n.Kind = StmtInvalid
			case n.Value.Decl != nil:
				n.Kind = StmtDeclaration
			case n.Value.Assembly != nil:
				n.Kind = StmtAssembly
			}
			if d := n.Value.Decl; d != nil && len(attrs) != 0 {
				leading := Specifiers{}
				leading.addAttributes(attrs)
				d.Attributes = append(leading.Attributes, d.Attributes...)
				d.Sequence = append(leading.Sequence, d.Sequence...)
				n.Attributes = nil
			}
		}
	}
	if (n.Kind == StmtLabel || n.Kind == StmtCase || n.Kind == StmtDefault) && !inBlock {
		n.Body = r.Statement(false)
	}
	if len(start) > len(r.Tokens) {
		n.End = start[len(start)-len(r.Tokens)-1]
	}

	return n
}
