package ir

import "github.com/addrummond/djnz51/internal/parse"

type token = parse.Token

// Source units cross the phase boundary once. Address specialization
// can revisit the same trees with a different set of parameter bindings.
type syntaxUnit struct {
	index  *Index
	name   string
	tree   *parse.Unit
	errors diagnostics
}

func readUnit(u Unit, runtime bool, tokenHint int) syntaxUnit {
	input := syntaxUnit{name: u.Name}
	var options parse.Options
	options.TokenHint = tokenHint
	if runtime {
		options.Typedefs = []string{"__fp_word48"}
	}
	input.tree = options.Parse(string(u.Source), u.Name, func(at token, msg string) { input.errors.report(at, "%s", msg) })
	return input
}

// Syntax diagnostics occupy their source position among declarations, so
// earlier semantic errors appear before later syntax errors.
func (p *frontend) visitUnit(unit *parse.Unit, hot map[string]int) {
	for _, d := range unit.Declarations {
		if len(*p.errors) >= maxDiagnostics {
			return
		}
		if d.Invalid != "" {
			p.errors.report(d.At, "%s", d.Invalid)
			continue
		}
		p.visitDeclaration(d, hot)
		p.failed = false
	}
}

func (p *frontend) visitDeclaration(d *parse.Declaration, hot map[string]int) {
	if len(d.Functions) > 0 && (d.Typedef || len(d.Declarators) == 0) {
		spec := d.Functions[0]
		p.fail(spec, "%s requires a function declaration", spec.Text)
		return
	}
	for _, v := range d.Storage {
		if v.Text == "constexpr" && (d.Typedef || len(d.Declarators) != 1) {
			p.fail(v, "constexpr requires a single object definition")
			return
		}
	}
	// The intent marker can accompany a code generation attribute. Keep
	// the original declaration intact for subsequent linkage passes.
	extended := false
	for _, a := range d.Attributes {
		if a.Namespace.Text == "djnz51" && a.Name.Text == "extended_inline" {
			if extended {
				p.fail(a.Name, "duplicate extended_inline attribute")
				return
			}
			if a.Parenthesized {
				p.fail(a.Name, "extended_inline takes no arguments")
				return
			}
			if d.Typedef || len(d.Declarators) == 0 || p.actionPlan != nil {
				p.fail(a.Name, "extended_inline requires a file-scope inline definition")
				return
			}
			extended = true
		}
		if a.Namespace.Text == "djnz51" && a.Name.Text == "private" && (d.Typedef || len(d.Declarators) == 0 || p.actionPlan != nil) {
			p.fail(a.Name, "private requires a file-scope function declaration")
			return
		}
		if a.Namespace.Text == "djnz51" && (a.Name.Text == "assert_handler" || stdioName(a.Name.Text)) && d.Body == nil {
			p.fail(a.Name, "%s requires a function definition", a.Name.Text)
			return
		}
	}
	switch {
	case d.Assertion != nil:
		p.checkAssertion(d)
	case d.Typedef:
		p.aliasDeclaration(d)
	case len(d.Declarators) > 0:
		p.declaration(p.linked, hot, d, extended)
	case d.Operand().Underlying != nil && !d.Operand().Defined:
		p.enumSpec(&d.Specifiers)
	case d.Operand().Defined || len(d.Keywords) == 1 && d.Keywords[0].Text == "enum":
		p.resolveSpec(&d.Specifiers)
	case len(d.Keywords) == 1 && (d.Keywords[0].Text == "struct" || d.Keywords[0].Text == "union"):
		union := d.Keywords[0].Text == "union"
		tag := d.Operand().Tag
		key := p.recordTag(tag, true)
		if old := p.tags[key]; len(old) == 0 {
			p.tags[key] = []field{{union: union}}
		} else if old[0].union != union {
			p.fail(tag, "conflicting tag kind")
		}
	default:
		p.fail(d.At, "expected identifier")
	}
}

func (p *frontend) aliasDeclaration(n *parse.Declaration) {
	base := p.resolveSpec(&n.Specifiers)
	if p.actionPlan != nil {
		p.planEffects(base.effects)
		base.effects = nil
	}
	for _, item := range n.Declarators {
		if item.Init != nil || n.Body != nil {
			p.fail(item.Name, "invalid typedef")
			return
		}
		t, id := p.composeType(base, item.Declarator)
		d, ops := p.projectDecl(base, t, id, namedDecl)
		if p.failed {
			return
		}
		d.pos = id
		if len(ops) > 0 {
			if ops[0].function() {
				d = p.callbackSignature(d, ops[0].op)
				d.funcAlias = true
				d.ctype = d.callback.ctype
			} else if ops[0].missing() && len(ops) > 1 && p.actionPlan != nil {
				p.localArray(&d, ops[1:], nil, true)
				if p.failed {
					return
				}
				if len(d.extents) == 0 {
					d.fixedStrides()
				}
				d.prependUnknownBound()
			} else if ops[0].missing() {
				// Preserve the unknown outer extent until each use supplies a bound.
				p.arrayBound(&d, true, ops, nil, "")
				if p.failed {
					return
				}
				if len(d.dims) == 0 {
					d.dims = []int{0}
				} else {
					d.dims[0] = 0
				}
				d.incomplete = false
			} else if p.actionPlan != nil {
				p.localArray(&d, ops, nil, true)
			} else {
				d.length = p.arrayBound(&d, false, ops, nil, "")
			}
		}
		d.bindShape()
		if d.ctype.variablyModified() {
			if p.actionPlan == nil {
				p.fail(id, "variably modified typedef requires block scope")
				return
			}
			// Distinguish identically spelled typedefs in disjoint scopes.
			d.name = p.localName(id.Text)
		}
		p.registerType(id, d)
	}
}

func (p *frontend) integerConstant(e *parse.Expr) (uint64, Type) {
	x := p.checkExpression(e, 0)
	if !x.scalar() || x.typ.real() {
		p.fail(e.At, "expected integer constant expression")
		return 0, Void
	}
	v, t := p.constantTreeValue(x)
	return uint64(signedValue(v, t)), t
}

func (p *frontend) checkAlignment(n *parse.Declaration) bool {
	p.ramAlignment(n, "")
	return len(n.Alignments) != 0
}

func (p *frontend) ramAlignment(n *parse.Declaration, attr string) int {
	alignment := 0
	for _, op := range n.Alignments {
		if op.Type != nil {
			t := p.namedType(op.Type)
			if t == nil || t.kind == cScalar && t.scalar == Void {
				p.fail(op.At, "alignment requires an object type")
			}
		} else if v, _ := p.integerConstant(op.Expr); v > 1 {
			if attr != "xdata" || v > 65536 || v&(v-1) != 0 {
				p.fail(op.At, "extended alignment requires a power of two up to 65536 on an XDATA object")
			} else {
				alignment = max(alignment, int(v))
			}
		}
	}
	return alignment
}

func (p *frontend) checkAssertion(n *parse.Declaration) {
	if n.At.Text == "_Static_assert" && len(n.Message) == 0 {
		p.extension(n.At, "C11 requires a message in _Static_assert")
	}
	message := p.stringParts(n.Message)
	test := p.checkExpression(n.Assertion, 0)
	if test == nil || test.typ == Void {
		p.fail(n.At, "invalid static assertion condition")
		return
	}
	q := p.evaluator()
	no := q.lowerTest(test)
	if q.failed {
		p.failed = true
		return
	}
	for _, j := range no {
		q.fn.Code[j].Target = q.pc() + 1
	}
	if p.evaluateConstant(q.fn, -1, n.At) == 0 {
		msg := "static assertion failed"
		if len(n.Message) > 0 {
			msg += ": " + string(message)
		}
		p.fail(n.At, "%s", msg)
	}
}

// An include or #line can switch files within a function. A line number
// shared by two presumed files has no unique file for a line-only consumer.
func bodyFiles(name token, body []parse.SourceLine) map[int]string {
	for _, t := range body {
		if t.File == name.File {
			continue
		}
		files := map[int]string{name.Line: name.File}
		for _, tok := range body {
			if prev, ok := files[tok.Line]; ok && prev != tok.File {
				files[tok.Line] = ""
			} else {
				files[tok.Line] = tok.File
			}
		}
		return files
	}
	return nil
}
