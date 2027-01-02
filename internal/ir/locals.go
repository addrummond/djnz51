package ir

import (
	"fmt"
	"slices"

	"github.com/addrummond/djnz51/internal/parse"
)

func (p *frontend) pushScope() {
	p.recordTags = append(p.recordTags, nil)
	p.enumTags = append(p.enumTags, map[string]*enumTag{})
	p.scopes = append(p.scopes, map[string]declaration{})
}

func (p *frontend) popScope() {
	p.recordTags = p.recordTags[:len(p.recordTags)-1]
	p.enumTags = p.enumTags[:len(p.enumTags)-1]
	p.scopes = p.scopes[:len(p.scopes)-1]
}

func (p *frontend) local(name string) (declaration, bool) {
	for _, scope := range slices.Backward(p.scopes) {
		if d, ok := scope[name]; ok {
			return d, true
		}
	}
	return declaration{}, false
}

// A nested callback bound can refer to a parameter of an enclosing
// function. A declaration between the two parameter lists hides that name.
func (p *frontend) parameter(name string) (*frontend, int) {
	for owner := p; owner != nil; owner = owner.outerParams {
		k, ok := owner.params[name]
		if !ok {
			continue
		}
		for _, scope := range p.scopes[owner.paramDepth:] {
			if _, shadowed := scope[name]; shadowed {
				return nil, 0
			}
		}
		return owner, k
	}
	return nil, 0
}

// Scope follows the declaration, independent of the storage duration.
func (p *frontend) localDeclaration(n *parse.Declaration, a *checkedAction, forInit bool) {
	p.actionPlan = a
	defer func() { p.actionPlan = nil }()
	if n.Assertion != nil || n.Typedef || len(n.Declarators) == 0 {
		p.visitDeclaration(n, nil)
		return
	}
	var attr string
	address := -1
	for _, a := range n.Attributes {
		if a.Namespace.Text != "djnz51" || a.Parenthesized && a.Name.Text != "xdata_at" || attr != "" {
			p.fail(a.Name, "expected djnz51 attribute")
			return
		}
		switch a.Name.Text {
		case "xdata_at":
			address = p.xdataAddress(n)
			attr = "xdata"
		case "data", "idata", "xdata":
			attr = a.Name.Text
		default:
			p.fail(a.Name, "this attribute requires file-scope declarations")
			return
		}
	}
	var static, extern, register, tls, ce bool
	for _, v := range n.Storage {
		switch v.Text {
		case "_Thread_local", "thread_local":
			tls = true
		case "constexpr":
			ce = true
		case "static":
			static = true
		case "extern":
			extern = true
		case "register":
			register = true
		case "auto":
		default:
			p.fail(v, "unsupported storage class")
			return
		}
	}
	if ce && (extern || tls || len(n.Declarators) != 1 || len(n.Storage) > 1 && (!static && !register || len(n.Storage) != 2)) {
		p.fail(n.At, "invalid constexpr declaration")
		return
	}
	if tls && (!static && !extern || p.module.model.Threads == 0 || len(n.Storage) != 2) || !tls && !ce && len(n.Storage) > 1 || len(n.Functions) > 0 {
		p.fail(n.At, "invalid local declaration")
		return
	}
	if attr != "" && !static && !extern {
		p.fail(n.At, "RAM placement requires static storage duration")
		return
	}
	spec := p.resolveSpec(&n.Specifiers)
	p.planEffects(spec.effects)
	spec.effects = nil
	alignment := p.ramAlignment(n, attr)
	aligned := len(n.Alignments) != 0
	if aligned && register {
		p.fail(n.At, "alignment on register object")
		return
	}

	scope := p.scopes[len(p.scopes)-1]
	for _, item := range n.Declarators {
		t, id := p.composeType(spec, item.Declarator)
		if p.failed {
			return
		}
		// Block-scope function declarations have implicit extern linkage.
		// Object declarators in the same list retain automatic storage.
		if extern || t.kind == cFunction {
			if t.kind == cFunction && (aligned || forInit || !extern && len(n.Storage) != 0) {
				p.fail(id, "invalid block function declaration")
				return
			}
			d, _ := p.linkedDeclarator(spec, false, true, attr, item, false, t, tls)
			if tls && !p.failed {
				p.threadLocal(d)
			}
			p.blockExtern(attr, d)
			p.constrainLayout(d, address, alignment)
			if p.failed {
				return
			}
			continue
		}
		d, ops := p.projectDecl(spec, t, id, namedDecl)
		if ce && !p.failed {
			p.qualifyConstant(&d, item, t)
		}
		pointer := d.stored != 0
		if p.failed {
			return
		}
		if d.layers != "" && d.tag != "" {
			p.fail(id, "expected pointer to a scalar pointer")
			return
		}
		if d.typ == Void && d.tag == "" && !pointer {
			p.fail(id, "void local %q", id.Text)
			return
		}
		_, param := p.params[id.Text]
		if _, exists := scope[id.Text]; exists || param && len(p.scopes) == 1 {
			p.fail(id, "duplicate local declaration %q", id.Text)
			return
		}
		d.pos = id
		d.register = register
		if incompleteFields(d.fields) {
			p.fail(id, "incomplete aggregate type")
			return
		}
		if static {
			if p.inlineWarningName != "" && !d.immutableRecord() {
				p.inlineDiagnostics.warnInline(id, p.unitName, p.inlineWarningName, "C11 forbids modifiable static or thread-local objects in an external-linkage inline definition")
			}
			d.static = true
			d.name = fmt.Sprintf("static.%s.%d.%s", p.signature.name, len(p.module.objects)+len(p.module.tables), id.Text)

			if tls {
				d.threadLocal = true
				p.threadLocal(d)
			}
			p.constrainLayout(d, address, alignment)
			if !tls && len(ops) > 0 && d.readOnly && !d.volatile && !d.boolean && d.atomic == 0 && d.tag == "" && d.typ.IsByte() {
				d.table = true
				d.length = p.arrayBound(&d, false, ops, item.Init, attr)
				if p.failed {
					return
				}
				d.bindShape()
				scope[id.Text] = d
				d.length = p.defineTable(d, item.Init, attr)
				d.bindShape()
				scope[id.Text] = d
				p.constrainRAM(d, attr)
				continue
			}
			if len(ops) > 0 {
				d.length = p.arrayBound(&d, false, ops, item.Init, attr)
			}
		} else {
			d.name = p.localName(id.Text)
			if len(ops) > 0 {
				p.localArray(&d, ops, item.Init, false)
			}
		}
		if p.failed {
			return
		}
		if scope[id.Text].enumerator {
			p.fail(id, "conflicting declaration of %q", id.Text)
			return
		}
		d.bindShape()
		scope[id.Text] = d
		if static {
			p.planObject(d)
			p.constrainRAM(d, attr)
			if item.Init != nil {
				p.globalValue(&d, item.Init)
				scope[id.Text] = d
			}
			continue
		}
		l := checkedLocal{object: d}
		if init := item.Init; init != nil {
			if !ce && d.tag != "" && d.length == 0 && !init.List {
				l.record = p.checkRecord(init.Expr, 0)
				if l.record == nil || !d.recordType().matches(l.record.object.recordType()) {
					p.fail(init.At, "incompatible aggregate value")
					return
				}
			} else {
				plan := p.planInitializer(d, init)
				if ce {
					p.constantWrites(&d, plan)
					l.object = d
					scope[id.Text] = d
				}
				if p.failed || !ce && !p.checkWrites(d, plan) {
					return
				}
				l.writes = plan.writes
			}
		}
		if n := len(a.locals); n > 0 && a.locals[n-1].effectsOnly {
			l.effects = a.locals[n-1].effects
			a.locals = a.locals[:n-1]
		}
		a.locals = append(a.locals, l)
	}
}

func (p *frontend) planEffects(e []typeEffect) {
	if len(e) > 0 {
		p.actionPlan.locals = append(p.actionPlan.locals, checkedLocal{effectsOnly: true, effects: e})
	}
}

// A block tag has a unique identity even after its spelling goes out of
// scope. Earlier typedefs and pointers retain the layout they were bound to.
func (p *frontend) recordTag(at token, declare bool) string {
	name := at.Text
	n := len(p.recordTags)
	for i := n - 1; i >= 0; i-- {
		if key := p.recordTags[i][name]; key != "" {
			return key
		}
		if p.enumTags[i+1][name] != nil {
			p.fail(at, "conflicting tag kind")
			return name
		}
		if declare {
			break
		}
	}
	if (n == 0 || !declare) && p.enumTags[0][name] != nil {
		p.fail(at, "conflicting tag kind")
		return name
	}
	if n == 0 || !declare && p.tags[name] != nil {
		return name
	}
	if p.recordTags[n-1] == nil {
		p.recordTags[n-1] = map[string]string{}
	}
	key := fmt.Sprintf("@tag.%s%d.%s", p.prefix, len(p.tags), name)
	p.recordTags[n-1][name] = key
	return key
}
