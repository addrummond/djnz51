package ir

import "github.com/addrummond/djnz51/internal/parse"

// Check the literal before allocating its storage. In an unevaluated operand
// the layout is all that is needed.
func (p *frontend) compoundPlan(s *parse.Expr) *checkedLocal {
	// Scalar, record and unevaluated checks can visit the same expression.
	// Its type name declares inline tags once per frontend pass. Lowering
	// still executes the initializer at each evaluation of the literal.
	if plan := p.literalPlans[s]; plan != nil {
		return plan
	}
	if len(s.Storage) > 0 {
		p.fail(s.At, "unsupported compound literal storage class")
		return nil
	}
	d := p.resolveSpec(&s.TypeName.Specifiers)
	t := p.deriveType(d.sourceType(), s.TypeName.Abstract)
	if t.kind == cFunction {
		return nil
	}
	d, ops := p.projectDecl(d, t, s.At, abstractDecl)
	d.pos = s.At
	if p.failed || d.funcAlias || d.typ == Void && d.tag == "" && d.stored == 0 {
		return nil
	}
	if d.callback != nil {
		d.name = p.localName("literal")
	}
	if len(ops) > 0 {
		d.length = p.arrayBound(&d, false, ops, s.Init, "")
		d.bindShape()
	}
	if p.failed {
		return nil
	}
	writes := p.planInitializer(d, s.Init)
	if !p.checkWrites(d, writes) || p.failed {
		return nil
	}
	plan := &checkedLocal{object: d, writes: writes.writes}
	if p.literalPlans == nil {
		p.literalPlans = make(map[*parse.Expr]*checkedLocal)
	}
	p.literalPlans[s] = plan
	return plan
}

func (p *lowerer) lowerLiteral(plan *checkedLocal) declaration {
	d := plan.object
	if d.name == "" {
		d.name = p.localName("literal")
	}
	p.defineObject(d)
	p.lowerWrites(d, plan.writes)
	return d
}
