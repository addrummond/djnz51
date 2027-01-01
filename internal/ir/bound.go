package ir

import "github.com/addrummond/djnz51/internal/parse"

// A prototype can describe a bound without evaluating it. A definition
// executes the bound once at entry, with the same parameter bindings.
type arrayBound struct {
	at    token
	fixed int
	value *checkedExpr
}

func (p *frontend) checkBound(s *parse.Expr, at token) arrayBound {
	x := p.checkExpression(s, 0)
	if !x.scalar() || x.typ.real() {
		p.fail(at, "expected integer array bound")
		return arrayBound{}
	}
	if !integerConstantTree(x) {
		return arrayBound{at: at, value: x}
	}
	n, t := p.constantTreeValue(x)
	if !p.failed && (n == 0 || n > maxObjectSize || t.Signed() && signedValue(n, t) < 0) {
		p.fail(at, "expected array size in 1..%d", maxObjectSize)
	}
	return arrayBound{at: at, fixed: int(n)}
}

// C11 6.6p6 allows a floating constant only as the immediate
// operand of a cast to integer. Foldability alone is insufficient.
func integerConstantTree(x *checkedExpr) bool {
	if !x.scalar() || x.typ.real() {
		return false
	}
	if x.constexpr {
		return true
	}
	switch x.kind {
	case exLiteral:
		return true
	case exCast:
		return x.left.kind == exLiteral && x.left.typ.real() || integerConstantTree(x.left)
	case exUnary:
		return integerConstantTree(x.left)
	case exBinary:
		return integerConstantTree(x.left) && integerConstantTree(x.right)
	case exSelect:
		return integerConstantTree(x.left) && integerConstantTree(x.third) && integerConstantTree(x.right)
	}
	return false
}

// Share the target constant evaluator, including its overflow diagnostics.
// No branch or temporary in the enclosing function needs to be rolled back.
func (p *frontend) constantTreeValue(x *checkedExpr) (uint64, Type) {
	return p.constantAt(x, x.at)
}

func (p *frontend) constantAt(x *checkedExpr, at token) (uint64, Type) {
	// A plain literal lowers to a single OpConst. Preserve its target
	// width without allocating a temporary function and callback graph.
	if x.kind == exLiteral && x.typ != Void && !p.failed && len(x.effects) == 0 &&
		x.atomic == nil && x.recordArg == nil && x.array == nil && !x.hasLocation() {
		return x.bits & x.typ.mask(), x.typ
	}
	q := p.evaluator()
	id := q.lowerExpression(x)
	if q.failed || id < 0 {
		p.fail(x.at, "expected integer constant expression")
		return 0, Void
	}
	return p.evaluateConstant(q.fn, id, at), q.fn.Temps[id]
}

// Even an invalid constant can contain calls, literals and address escapes.
// Its scratch IR must never publish their storage or reachability.
func (p *frontend) evaluator() *lowerer {
	return &lowerer{fn: &Func{}, phaseContext: p.phaseContext,
		program:   &Program{FarPointers: p.model.FarPointers, Bools: map[string]bool{}},
		callbacks: newCallbacks(), addresses: &addressPlan{full: map[string]bool{}}}
}
