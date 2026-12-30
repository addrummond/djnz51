package ir

import "github.com/addrummond/djnz51/internal/parse"

// Only selectors and function designators carry a callbackRef. A pointer
// to a selector uses ordinary object addressing, including row strides.
type callbackRef struct {
	sig, target *declaration
	cast        bool
}

// Null has the other operand's signature but never its target.
func (x *checkedExpr) convertNullCallback(sig *declaration) {
	*x = checkedExpr{kind: exLiteral, at: x.at, typ: Uint, cb: &callbackRef{sig: sig}, ctype: sig.ctype.pointer()}
}

func (p *frontend) checkCallback(s *parse.Expr, sig *declaration, depth int) *checkedExpr {
	return p.assignmentValue(p.checkExpression(s, depth+1), lvalue{callback: sig}, "assignment")
}

// Propagate selectors only during lowering. Aliasing a slot also
// propagates subsequent writes back to the original storage.
func (p *lowerer) lowerCallback(x *checkedExpr, dst string) int {
	if p.failed {
		return -1
	}
	if p.fn.Name == "" {
		dst = ""
	}
	if x.kind == exComma {
		p.lowerExpression(x.left)
		return p.lowerCallback(x.right, dst)
	}
	if x.kind == exCast && x.cb != nil && x.left.cb != nil {
		return p.lowerCallback(x.left, dst)
	}
	if x.kind == exSelect {
		no := p.lowerTest(x.left)
		y := p.lowerCallback(x.third, dst)
		return p.mergeConditional(x.at, no, y, false, func() int { return p.lowerCallback(x.right, dst) })
	}
	if x.cb != nil && x.cb.target != nil {
		n := p.registerTarget(*x.cb.target, dst, p.fn.Name, x.at)
		return p.value(Uint, Inst{Op: OpConst, Line: x.at.Line, Value: n})
	}
	if dst != "" {
		if x.pointer != nil && x.flow != "" {
			p.callbacks.alias(p.fn.Name, dst, x.flow)
		} else {
			p.callbacks.flows = append(p.callbacks.flows, callbackFlow{owner: p.fn.Name, dst: dst, src: x.flow})
		}
	}
	v := p.lowerExpression(x)
	if x.pointer != nil {
		return p.address(x.base, v, x.at)
	}
	return v
}

// Taking an object pointer through an untyped interface (including
// memcpy) can transfer selectors without a typed callback assignment.
func (p *lowerer) eraseCallbackAddress(x *checkedExpr) {
	if x.pointer != nil && x.ctype.containsCallback() && x.flow != "" {
		p.callbacks.alias(p.fn.Name, x.flow, "@erased.selectors")
	}
}
