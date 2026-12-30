package ir

import (
	"strings"

	"github.com/addrummond/djnz51/internal/parse"
)

// The reference, expected value, desired value and memory orders are
// evaluated before the atomic region. Record results have their own storage.
type checkedAtomic struct {
	orders                            orders
	update                            Operation
	op                                string
	place                             *checkedExpr
	record, desired                   *checkedRecord
	expected, value, success, failure *checkedExpr
	result                            structParam
}

func (p *frontend) checkAtomic(at token, args []*parse.Expr, depth int) *checkedExpr {
	if depth >= 512 {
		return nil
	}
	name := strings.TrimPrefix(at.Text, atomicPrefix)
	op := strings.TrimSuffix(name, "_explicit")
	plan := &checkedAtomic{op: op}
	x := &checkedExpr{at: at, kind: exAtomic, atomic: plan, typ: Void}
	scalar := func(e *parse.Expr) *checkedExpr {
		v := p.checkExpression(e, depth+1)
		if !v.scalar() {
			p.fail(e.At, "expected scalar atomic argument")
			return nil
		}
		return v
	}
	bad := func() *checkedExpr { p.fail(at, "invalid arguments to atomic %s", op); return nil }
	if op == "thread_fence" || op == "signal_fence" {
		if len(args) != 1 {
			return bad()
		}
		plan.success = scalar(args[0])
		plan.orders = p.atomicOrders(plan, at)
		return x
	}
	cas := op == "compare_exchange_strong" || op == "compare_exchange_weak"
	if name != op {
		if cas {
			if len(args) < 1 {
				return bad()
			}
			plan.failure = scalar(args[len(args)-1])
			args = args[:len(args)-1]
		}
		if len(args) < 1 {
			return bad()
		}
		plan.success = scalar(args[len(args)-1])
		args = args[:len(args)-1]
	}
	plan.orders = p.atomicOrders(plan, at)
	if p.failed {
		return nil
	}
	if len(args) == 0 {
		return bad()
	}
	ref := args[0]
	args = args[1:]
	var l lvalue
	var readOnly bool
	if ref.Kind == parse.ExprPrefix && ref.At.Text == "&" {
		obj := ref.Left
		plan.place = p.checkExpression(obj, depth+1)
		if plan.place == nil && !p.failed {
			if r := p.checkRecord(obj, depth+1); r != nil && r.object.atomic != 0 {
				plan.record = r
				readOnly = r.object.readOnly
			}
		}
	} else {
		a := p.checkExpression(ref, depth+1)
		if a != nil && a.pointer != nil {
			slot := a.pointer
			if slot.record.tag != "" && slot.layers == "" && slot.atomicTarget != 0 {
				plan.record = &checkedRecord{object: slot.record.layout(), base: a, at: ref.At}
				readOnly = slot.stored.constant()
			} else {
				v := &checkedExpr{kind: exIndirect, at: ref.At, left: a}
				if v.indirection(a) {
					v.flow = a.flow
					if a.ctype != nil {
						v.ctype = a.ctype.decay().element
					}
					plan.place = v
				}
			}
		}
	}
	var record structParam
	if plan.record != nil {
		record = plan.record.object.recordType()
	} else {
		v := plan.place
		if v != nil && v.addressable() {
			readOnly = !v.modifiable
			if v.place != nil {
				l = *v.place
			} else if v.pointer != nil {
				l = *v.pointer
			} else if v.left != nil && v.left.pointer != nil {
				l = pointedValue(v.left.pointer.pointee, "", -1, 0)
				l.atomic = v.left.pointer.atomicTarget
			}
		}
		if l.atomic == 0 {
			p.fail(at, "expected pointer to atomic object")
			return nil
		}
	}
	if readOnly && op != "load" && op != "is_lock_free" {
		p.fail(at, "cannot modify const atomic object")
		return nil
	}
	if op != "is_lock_free" && (l.atomic == atomicFlag) != strings.HasPrefix(op, "flag_") {
		p.fail(at, "expected matching atomic flag operation")
		return nil
	}
	// A function pointer is stored as an integer selector, but the
	// expected and desired operands must match its source signature.
	var callback *declaration
	if v := plan.place; v != nil && v.ctype != nil && v.ctype.kind == cPointer && v.ctype.element.kind == cFunction {
		callback = v.ctype.element.signature
	}
	if cas {
		if len(args) == 0 {
			return bad()
		}
		target := lvalue{stored: mutablePointer, pointee: pointedType(l.typ, l.boolean), source: l.source, record: record}
		if record.tag != "" {
			target.ctype = (&sourceType{kind: cRecord, record: record}).pointer()
		} else {
			target.ctype = (&sourceType{scalar: target.pointee, source: l.source}).pointer()
		}
		if l.isPointer() {
			target = l
			target.layers = l.layers.add(false, false)
			target.atomic = 0
			target.ctype = unqualifiedValue(l.ctype).pointer()
		}
		if callback != nil {
			target.ctype = unqualifiedValue(plan.place.ctype).pointer()
		}
		plan.expected = p.convertedValue(p.checkExpression(args[0], depth+1), target)
		if plan.expected == nil {
			return bad()
		}
		args = args[1:]
	}
	switch op {
	case "is_lock_free", "flag_test_and_set", "flag_clear", "load":
		if len(args) != 0 {
			return bad()
		}
	case "compare_exchange_strong", "compare_exchange_weak", "exchange", "init", "store":
		if len(args) != 1 {
			return bad()
		}
		if record.tag != "" {
			plan.desired = p.checkRecord(args[0], depth+1)
			if plan.desired == nil || !record.matches(plan.desired.object.recordType()) {
				return bad()
			}
		} else {
			if callback != nil {
				l.callback = callback
			}
			v := p.checkExpression(args[0], depth+1)
			plan.value = p.convertedValue(v, l)
			if plan.value == nil && callback == nil && l.stored == 0 {
				p.fail(args[0].At, "expected scalar atomic argument")
			}
			if plan.value == nil {
				return bad()
			}
		}
	case "fetch_add", "fetch_sub", "fetch_and", "fetch_or", "fetch_xor":
		if len(args) != 1 || record.tag != "" || callback != nil || l.boolean || l.isPointer() && op != "fetch_add" && op != "fetch_sub" {
			return bad()
		}
		plan.update = map[string]Operation{"fetch_add": OpAdd, "fetch_sub": OpSub, "fetch_or": OpOr, "fetch_and": OpAnd, "fetch_xor": OpXor}[op]
		plan.value = scalar(args[0])
		if plan.value == nil || plan.value.typ.real() || l.typ.real() || l.isPointer() && l.pointee == Void && l.record.tag == "" && l.layers == "" {
			return bad()
		}
	default:
		return bad()
	}
	switch {
	case op == "store" || op == "init" || op == "flag_clear":
	case op == "is_lock_free" || op == "flag_test_and_set" || cas:
		x.typ = Byte
	case record.tag != "":
		plan.result = record
	case callback != nil:
		x.typ, x.flow, x.ctype = Uint, plan.place.flow, unqualifiedValue(plan.place.ctype)
		x.cb = &callbackRef{sig: callback}
	default:
		x.typ = l.typ
		if l.isPointer() {
			l.atomic = 0
			x.pointer = &l
			x.flow = plan.place.flow
			x.ctype = unqualifiedValue(l.ctype)
		}
	}
	return x
}

// Dynamic orders retain their evaluation and use sequential consistency.
func (p *frontend) memoryOrder(v *checkedExpr) int {
	if v == nil || p.failed {
		return -1
	}
	if v.typ.real() {
		p.fail(v.at, "expected memory order")
		return -1
	}
	if !integerConstantTree(v) {
		return -1
	}
	n, _ := p.constantTreeValue(v)
	if n > 5 {
		p.fail(v.at, "invalid memory order")
		return -1
	}
	return int(n)
}

func (p *frontend) atomicOrders(a *checkedAtomic, at token) orders {
	op := a.op
	if a.success == nil {
		return seqOrder
	}
	s := p.memoryOrder(a.success)
	order := orders{s, -1}
	switch op {
	case "load":
		if s == 3 || s == 4 {
			p.fail(at, "invalid memory order for atomic load")
		}
	case "store", "flag_clear":
		if s == 1 || s == 2 || s == 4 {
			p.fail(at, "invalid memory order for atomic store")
		}
	case "compare_exchange_weak", "compare_exchange_strong":
		f := p.memoryOrder(a.failure)
		order.failure = f
		// Release has no acquire component. The failure path is a load.
		if f == 3 || f == 4 || s >= 0 && f > [...]int{0, 1, 2, 0, 2, 5}[s] {
			p.fail(at, "invalid compare-exchange failure order")
		}
	}
	return order
}
