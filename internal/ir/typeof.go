package ir

import "github.com/addrummond/djnz51/internal/parse"

// Checking a type can discover runtime work. Keep it with the use of the
// specifier: a shared declaration executes it once, an unevaluated outer
// expression discards it, and a typedef stores only the resulting type.
type typeEffect struct {
	operand *checkedExpr
	shape   *arrayPlan
}

func (p *lowerer) lowerTypeEffects(effects []typeEffect) {
	for _, e := range effects {
		if p.failed {
			return
		}
		if e.shape != nil {
			p.lowerExtents(e.shape)
		} else {
			p.lowerExpression(e.operand)
		}
	}
}

func (p *frontend) typeof(op *parse.Operand) declaration {
	var t *sourceType
	if op.Type != nil {
		t = p.namedType(op.Type)
	} else {
		t = p.operandTypeFor(op.Expr, 0, typeofOperand)
	}
	if t == nil || p.failed {
		p.fail(op.At, "invalid operand of %s", op.At.Text)
		return declaration{}
	}
	var v *checkedExpr
	// C23 6.7.3.6 includes pointers to VLAs, even though sizeof on the
	// pointer itself is constant. A VLA designator computes its address.
	if op.Expr != nil && t.variablyModified() {
		v = p.checkExpression(op.Expr, 0)
		if v == nil {
			p.fail(op.At, "invalid variably modified operand of %s", op.At.Text)
			return declaration{}
		}

		// A cast in this operand can introduce a bound. Reuse the slots
		// planned for that cast rather than planning a second evaluation.
		if t.kind == cPointer && v.pointer != nil {
			copyType := *v.ctype.decay()
			ptr := &copyType
			ptr.qualifiers, ptr.atomic = t.qualifiers, t.atomic
			t = ptr
		} else if t.kind == cArray && v.kind == exSubrow {
			t = v.left.ctype.decay().element
		}
	}
	d := p.typeDeclaration(t, op.At)
	if p.failed {
		return declaration{}
	}
	if op.At.Text == "typeof_unqual" {
		d.readOnly, d.volatile, d.atomic = false, false, 0
		d.ctype = t.qualified(false, false, false, 0)
	}
	if v != nil {
		d.effects = append(d.effects, typeEffect{operand: v})
	}
	return d
}

// sizeof stops at a pointer. typeof also inspects its target.
func (t *sourceType) variableArray() bool {
	for ; t.kind == cArray; t = t.element {
		if t.runtime.slot != "" || t.boundValue != nil {
			return true
		}
	}
	return false
}

func (t *sourceType) variablyModified() bool {
	for ; t != nil; t = t.element {
		if t.runtime.slot != "" || t.boundValue != nil {
			return true
		}
	}
	return false
}
