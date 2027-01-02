package ir

import (
	"fmt"
	"github.com/addrummond/djnz51/internal/parse"
)

type statementKind uint8

const (
	actionStmt statementKind = iota
	blockStmt
	branchStmt
	loopStmt
	switchStmt
	caseStmt
	defaultStmt
	labelStmt
	gotoStmt
	breakStmt
	continueStmt
	metadataStmt
	requireStmt
	returnStmt
)

type checkedStatement struct {
	kind             statementKind
	at               token
	region           *SpeedRegion
	items            []*checkedStatement
	body, otherwise  *checkedStatement
	action, step     checkedAction
	test             *checkedExpr
	postTest         bool
	target           *checkedStatement
	caseValue        uint64
	assertionMessage string
	metadata         *checkedMetadata
}

type checkedAction struct {
	checked *checkedExpr
	record  *checkedRecord
	locals  []checkedLocal
	asm     *checkedAssembly
	cursor  *cursorAction
}

type checkedLocal struct {
	effectsOnly bool
	object      declaration
	effects     []typeEffect
	writes      []initWrite
	record      *checkedRecord
	parameter   int
	copyParam   bool
}

// Ordinals identify bindings independently of the slots chosen during emission.
func (p *phaseContext) localName(name string) string {
	n := p.nextLocal
	p.nextLocal++
	return fmt.Sprintf("@%s.%d.%s", p.signature.name, n, name)
}

type bodyChecker struct {
	root *parse.Stmt
	*frontend
	loops     int
	selection *caseScope
	targets   map[string]labelSite
	jumps     []labelSite
}

func (p *frontend) checkBody(tree *parse.Stmt) *checkedStatement {
	c := bodyChecker{frontend: p, root: tree}
	before := len(*p.errors)
	b := c.statement(tree)
	if before == len(*p.errors) {
		c.resolveLabels()
	}
	if before != len(*p.errors) {
		return nil
	}
	return b
}

func (c *bodyChecker) statement(n *parse.Stmt) *checkedStatement {
	if n == nil || c.failed {
		return nil
	}
	t := n.At
	s := &checkedStatement{at: t}
	s.region = c.checkRegion(n)
	if c.failed {
		return nil
	}
	// Selection and iteration statements each introduce a block scope,
	// including declarations inside their controlling expressions.
	switch n.Kind {
	case parse.StmtIf, parse.StmtSwitch, parse.StmtWhile, parse.StmtDo, parse.StmtFor:
		c.pushScope()
		defer c.popScope()
	}
	switch n.Kind {
	case parse.StmtEmpty:
	case parse.StmtBlock:
		s.kind = blockStmt
		if n != c.root || len(c.scopes) == 0 {
			c.pushScope()
			defer c.popScope()
		}
		if len(c.scopes) == 1 {
			c.recordParameters(&s.action)
		}
		for _, item := range n.Items {
			if len(*c.errors) >= maxDiagnostics {
				break
			}
			s.items = append(s.items, c.statement(item))
			c.failed = false
		}
	case parse.StmtDeclaration, parse.StmtAssembly, parse.StmtExpression, parse.StmtInvalid:
		s.action = c.action(&n.Value, false)
	case parse.StmtIf:
		s.kind = branchStmt
		s.test = c.guard(&n.Condition)
	case parse.StmtSwitch:
		s.kind = switchStmt
		x := c.checkExpression(n.Condition.Expr, 0)
		if x != nil && x.typ == Void {
			c.fail(t, "void switch expression")
		} else if !x.scalar() {
			c.invalidClause(&n.Condition)
		} else if x.typ.real() {
			c.fail(t, "switch requires an integer")
		}
		if c.failed {
			return nil
		}
		s.test = x
		outer := c.selection
		c.selection = &caseScope{typ: max(Int, x.typ), active: c.activeArrays(), caseLines: map[uint64]int{}}
		defer func() { c.selection = outer }()
	case parse.StmtCase, parse.StmtDefault:
		c.caseLabel(n, s)
	case parse.StmtLabel:
		c.label(s)
	case parse.StmtGoto:
		s.kind = gotoStmt
		c.jumps = append(c.jumps, labelSite{s, n.Target, c.activeArrays()})
	case parse.StmtWhile, parse.StmtFor, parse.StmtDo:
		s.kind = loopStmt
		c.loops++
		defer func() { c.loops-- }()
		if n.Kind == parse.StmtFor {
			if d := n.Init.Decl; d != nil {
				for _, v := range d.Storage {
					switch v.Text {
					case "auto", "register":
					default:
						c.fail(v, "%s declaration in for initializer", v.Text)
						return nil
					}
				}
				if !c.checkForAttributes(d.Attributes) {
					return nil
				}
				for _, item := range d.Declarators {
					if !c.checkForAttributes(item.Attributes) {
						return nil
					}
					for _, op := range item.Ops {
						if !c.checkForAttributes(op.Attributes) {
							return nil
						}
					}
				}
			}
			s.action = c.action(&n.Init, true)
		}
		if n.Kind == parse.StmtDo {
			s.postTest = true
			s.body = c.substatement(n.Body)
			s.test = c.guard(&n.Condition)
			c.checkEmptyLoop(n, s.test)
			return s
		}
		if !n.Condition.Empty {
			s.test = c.guard(&n.Condition)
		}
		c.checkEmptyLoop(n, s.test)
		if n.Kind == parse.StmtFor {
			s.step = c.action(&n.Step, false)
		}
	case parse.StmtBreak:
		if c.loops == 0 && c.selection == nil {
			c.fail(t, "break outside loop or switch")
		}
		s.kind = breakStmt
	case parse.StmtContinue:
		if c.loops == 0 {
			c.fail(t, "continue outside loop")
		}
		s.kind = continueStmt
	case parse.StmtMetadata:
		s.kind = metadataStmt
		m := n.Metadata
		data := &checkedMetadata{label: MetadataLabel{string(c.stringParts(m.Schema)), string(c.stringParts(m.Field))}}
		s.metadata = data
		if data.label.Schema == "" || data.label.Field == "" {
			c.fail(t, "metadata needs nonempty schema and field names")
			break
		}
		for k, v := range m.Values {
			x := c.checkExpression(v, 0)
			if !x.scalar() || x.typ.real() || x.ctype != nil && x.ctype.kind != cScalar || !metadataOperand(x) {
				c.fail(t, "metadata requires side-effect-free integer operands")
				break
			}
			data.values[k] = x
		}
	case parse.StmtRequire:
		s.kind = requireStmt
		s.assertionMessage = string(c.stringParts(n.AssertionMessage))
		x := c.checkExpression(n.Value.Expr, 0)
		if x != nil && x.typ == Void {
			c.fail(t, "__djnz51_consteval_assert expects a scalar expression")
		} else if !x.scalar() {
			c.invalidClause(&n.Value)
		}
		s.test = x
	case parse.StmtReturn:
		s.kind = returnStmt
		s.action = c.returnValue(t, &n.Value)
	default:
		panic("unknown statement")
	}
	s.body = c.substatement(n.Body)
	s.otherwise = c.substatement(n.Otherwise)
	return s
}

func (c *bodyChecker) substatement(n *parse.Stmt) *checkedStatement {
	if n != nil && n.Kind != parse.StmtBlock {
		c.pushScope()
		defer c.popScope()
	}
	return c.statement(n)
}

func (p *frontend) guard(v *parse.Clause) *checkedExpr {
	if p.failed {
		return nil
	}
	x := p.checkExpression(v.Expr, 0)
	if x == nil || x.typ == Void {
		p.invalidClause(v)
	}
	return x
}

func (p *frontend) action(v *parse.Clause, forInit bool) (a checkedAction) {
	if p.failed || v.Empty {
		return
	}
	if v.Decl != nil {
		p.localDeclaration(v.Decl, &a, forInit)
	}
	if v.Message != "" {
		p.fail(v.Err, "%s", v.Message)
		return
	}
	if v.Decl != nil {
		return
	}
	if v.Assembly != nil {
		a.asm = p.checkAssembly(v.Assembly)
		return
	}
	e := v.Expr
	if e != nil && e.Kind == parse.ExprCall {
		if a.cursor = p.checkCursorCall(e); a.cursor != nil || p.failed {
			return
		}
	}
	a.checked = p.discardable(e, 0)
	if a.checked == nil {
		p.invalidClause(v)
	}
	return
}

func (p *frontend) returnValue(t token, v *parse.Clause) (a checkedAction) {
	if v.Message != "" {
		p.fail(v.Err, "%s", v.Message)
		return
	}
	d := p.signature
	if v.Empty {
		if d.typ != Void {
			p.fail(t, "expected a return value")
		}
		return
	}
	e := v.Expr
	if d.tag != "" {
		a.record = p.checkRecord(e, 0)
		if a.record != nil && !d.recordType().matches(a.record.object.recordType()) {
			p.fail(t, "incompatible aggregate value")
		}
	} else if d.typ != Void {
		dst := d.objectSlot()
		dst.callback = d.callbackResult
		a.checked = p.assignmentValue(p.checkExpression(e, 0), dst, "return expression")
	}
	if a.checked == nil && a.record == nil {
		if d.typ == Void && d.tag == "" {
			p.fail(t, "value returned from void function")
		} else {
			p.fail(t, "incompatible return expression")
		}
	}
	return
}

func (p *frontend) checkRegion(n *parse.Stmt) *SpeedRegion {
	for _, a := range n.Attributes {
		if a.Namespace.Text == "djnz51" && a.Name.Text == "hot" {
			if len(n.Attributes) != 1 || (n.Kind != parse.StmtBlock && n.Kind != parse.StmtWhile && n.Kind != parse.StmtFor && n.Kind != parse.StmtDo) {
				p.fail(a.Name, "hot requires a loop or compound statement")
				return nil
			}
			level, budget := 2, -1
			if len(a.Args) > 0 {
				v, _ := p.integerConstant(a.Args[0])
				level = int(v)
			}
			if a.Parenthesized && len(a.Args) == 0 || len(a.Args) > 2 || level < 1 || level > 3 {
				p.fail(a.Name, "hot requires a level from 1 to 3 and an optional byte budget")
				return nil
			}
			if len(a.Args) == 2 {
				v, _ := p.integerConstant(a.Args[1])
				if v > 65536 {
					p.fail(a.Name, "hot byte budget must be between 0 and 65536")
					return nil
				}
				budget = int(v)
			}
			if p.failed {
				return nil
			}
			p.nextRegion++
			return &SpeedRegion{Key: fmt.Sprintf("@region.%s.%d", p.signature.name, p.nextRegion), Level: level, Budget: budget}
		}
		if a.Namespace.Text != "" || a.Name.Text != "fallthrough" || n.Kind != parse.StmtEmpty || a.Parenthesized {
			p.fail(a.Name, "unsupported statement attribute")
			return nil
		}
	}
	return nil
}

func (p *frontend) invalidClause(c *parse.Clause) {
	if c.Message != "" {
		p.fail(c.Err, "%s", c.Message)
		return
	}
	p.fail(c.At, "invalid expression")
}

func (c *bodyChecker) checkForAttributes(attrs []parse.Attribute) bool {
	for _, a := range attrs {
		if a.Namespace.Text == "djnz51" {
			switch a.Name.Text {
			case "data", "idata", "xdata":
				c.fail(a.Name, "RAM placement is invalid in a for initializer")
				return false
			}
		}
	}
	return true
}
