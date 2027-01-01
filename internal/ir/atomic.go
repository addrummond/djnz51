package ir

import (
	"strings"

	"github.com/addrummond/djnz51/internal/asm51"
)

type atomicKind uint8

const (
	atomicObject atomicKind = iota + 1
	atomicFlag
)

func (d *declaration) makePointer(typ Type) {
	d.atomicTarget, d.atomic = d.atomic, 0
	d.record = structParam{d.tag, d.fields}
	d.tag, d.fields = "", nil
	d.pointee, d.boolean = d.pointedType(), false
	d.typ = typ
	d.stored = pointerQualifiers(d.readOnly, d.volatile)
	d.volatile, d.readOnly = false, false
}

// AtomicAccess uses the opaque assembly barrier's existing argument,
// result and liveness rules. All orders currently receive seq_cst ordering.
type AtomicAccess struct {
	Op, Phase      string
	Order, Failure int
}
type orders struct{ success, failure int }

var seqOrder = orders{5, 5}

func (p *lowerer) atomicBarrier(at token, op, phase string, order orders, arg int) int {
	b := &asm51.Block{}
	i := Inst{Op: OpAsm, Dst: -1, Line: at.Line, InstExtra: &InstExtra{Block: b}, Atomic: &AtomicAccess{op, phase, order.success, order.failure}}
	if arg >= 0 {
		kind := "a"
		if phase == "flag" {
			kind = "r"
		}
		b.Bindings = append(b.Bindings, asm51.Binding{Kind: kind, Input: 0, Output: -1})
		i.Args = []int{arg}
	}
	result := phase == "enter" || phase == "flag"
	if result {
		b.Bindings = append(b.Bindings, asm51.Binding{Kind: "a", Input: -1, Output: 0})
	}
	p.emit(i)
	if result {
		return p.value(Byte, Inst{Op: OpAsmOut, Line: at.Line})
	}
	return -1
}

func (p *lowerer) beginAtomic(at token, op string, order orders, mask bool) func() {
	phase, end := "before", "after"
	if mask {
		phase, end = "enter", "leave"
	}
	saved := p.atomicBarrier(at, op, phase, order, -1)
	return func() { p.atomicBarrier(at, op, end, order, saved) }
}

// The load and store of a single byte each have one observable access.
// Keep the entire read-modify-write protected, including any carries.
func (p *lowerer) atomicScalar(l lvalue, at token, op string, update Operation, x, expected int, order orders, oldResult bool) int {
	if p.failed {
		return -1
	}
	l.atomic = 0
	if op == "init" {
		return p.rawStore(l, x, at)
	}
	if l.isPointer() && (update == OpAdd || update == OpSub) {
		x = p.storedStep(x, l, at)
	}
	// Convert the desired value before masking. A floating conversion
	// can call a software helper and only the memory transfer needs EA clear.
	if x >= 0 && update == OpInvalid {
		if l.boolean {
			x = p.boolean(x, at)
			l.boolean = false
		} else {
			x = p.convert(x, l.typ, at)
		}
	}
	finish := p.beginAtomic(at, op, order, !l.typ.IsByte() || op != "load" && op != "store")
	defer finish()
	if op == "store" {
		return p.rawStore(l, x, at)
	}
	if expected >= 0 {
		// Compare representations, including signed zeros and NaN payloads.
		bits := l
		bits.typ = l.typ.storage()
		old := p.rawLoad(bits, at)
		exp := lvalue{typ: bits.typ, index: expected, stored: mutablePointer}
		eq := p.binary(OpEq, at, old, p.rawLoad(exp, at))
		return p.compareExchange(at, eq, func() { p.rawStore(l, x, at) }, func() { p.rawStore(exp, old, at) })
	}
	old := p.rawLoad(l, at)
	if op == "load" {
		return old
	}
	if update != OpInvalid {
		x = p.binary(update, at, old, x)
	}
	next := p.rawStore(l, x, at)
	if oldResult {
		return old
	}
	return next
}

// The expected value changes only on failure. Weak operations may
// always use the strong implementation.
func (p *lowerer) compareExchange(at token, eq int, yes, no func()) int {
	if p.failed {
		return -1
	}
	skip := p.emit(Inst{Op: OpJz, X: eq, Line: at.Line})
	yes()
	one := p.value(Int, Inst{Op: OpConst, Value: 1, Line: at.Line})
	result := p.mergeConditional(at, []int{skip}, one, true, func() int {
		no()
		return p.value(Int, Inst{Op: OpConst, Line: at.Line})
	})
	return p.convert(result, Byte, at)
}

const atomicPrefix = "__djnz51_atomic_"

type atomicResult struct {
	value   int
	record  recordRef
	pointer lvalue
}

func (p *lowerer) lowerAtomic(expr *checkedExpr) atomicResult {
	at, a := expr.at, expr.atomic
	op := a.op
	empty := atomicResult{value: -1}
	if p.failed {
		return empty
	}
	if op == "thread_fence" || op == "signal_fence" {
		p.lowerExpression(a.success)
		p.atomicBarrier(at, op, "fence", a.orders, -1)
		return empty
	}
	var l lvalue
	var r, desired recordRef
	if a.record != nil {
		r = p.lowerRecordDesignator(a.record)
	} else {
		l = p.lowerPlace(a.place)
	}
	if op == "is_lock_free" {
		var bit uint64
		if l.atomic == atomicFlag {
			bit = 1
		}
		return atomicResult{value: p.value(Byte, Inst{Op: OpConst, Line: at.Line, Value: bit})}
	}
	expected, x := -1, -1
	if a.expected != nil {
		expected = p.address(a.expected.base, p.lowerExpression(a.expected), at)
	}
	if a.desired != nil {
		desired = p.lowerRecord(a.desired)
	}
	if a.value != nil && (a.value.cb != nil || a.value.ctype.containsCallback()) {
		x = p.lowerCallback(a.value, a.place.flow)
		if a.expected != nil {
			// A failed comparison copies the observed selector to expected.
			if a.value.pointer != nil {
				p.callbacks.alias(p.fn.Name, a.expected.flow, a.place.flow)
			} else {
				p.callbacks.flows = append(p.callbacks.flows, callbackFlow{owner: p.fn.Name, dst: a.expected.flow, src: a.place.flow})
			}
		}
	} else if a.value != nil {
		x = p.lowerExpression(a.value)
		if a.value.pointer != nil {
			x = p.address(a.value.base, x, at)
		}
		if a.update != OpInvalid && !l.isPointer() {
			x = p.convert(x, l.typ, at)
		}
	}
	if a.success != nil {
		p.lowerExpression(a.success)
	}
	if a.failure != nil {
		p.lowerExpression(a.failure)
	}
	order := a.orders
	if p.failed {
		return empty
	}
	if a.record != nil {
		return p.atomicRecordCall(at, r, op, order, desired, expected)
	}
	if op == "flag_test_and_set" {
		index := l.index
		if index < 0 {
			index = p.value(Byte, Inst{Op: OpConst, Line: at.Line})
		}
		if l.name != "" {
			index = p.address(l.name, p.convert(index, Byte, at), at)
		}
		ptr := p.convert(index, Byte, at)
		return atomicResult{value: p.atomicBarrier(at, op, "flag", order, ptr)}
	}
	if op == "flag_clear" {
		op = "store"
		x = p.value(Byte, Inst{Op: OpConst, Line: at.Line})
	}
	if a.update != OpInvalid {
		op = atomicUpdate(a.update)
	}
	v := p.atomicScalar(l, at, op, a.update, x, expected, order, true)
	if op == "store" || op == "init" {
		return empty
	}
	if l.isPointer() && expected < 0 {
		return atomicResult{value: v, pointer: l}
	}
	return atomicResult{value: v}
}

// Aggregate values are copied into private temporaries. All argument
// evaluation (including arbitrary function calls) precedes masking.
func (p *lowerer) atomicRecordCall(at token, r recordRef, op string, order orders, desired recordRef, ptr int) atomicResult {
	empty := atomicResult{value: -1}
	s := r.d.recordType()
	r.d.atomic = 0
	expected := recordRef{s.layout(), ptr}
	if op != "init" {
		defer p.beginAtomic(at, op, order, true)()
	}
	if op == "store" || op == "init" {
		p.copyRecord(r, desired, at)
		return empty
	}
	old := p.recordTemp(s, at)
	p.copyRecord(old, r, at)
	if op == "exchange" {
		p.copyRecord(r, desired, at)
	}
	if strings.HasPrefix(op, "compare_exchange_") {
		equal := p.value(Int, Inst{Op: OpConst, Value: 1, Line: at.Line})
		off := 0
		for _, f := range r.d.fields {
			width := f.storageType().Width()
			if width == 0 || f.union && width != r.d.elementSize() {
				continue
			}
			left, right := p.recordUnit(old, f, off, at), p.recordUnit(expected, f, off, at)
			left.typ, right.typ = left.typ.storage(), right.typ.storage()
			a, b := p.rawLoad(left, at), p.rawLoad(right, at)
			eq := p.binary(OpEq, at, a, b)
			equal = p.binary(OpAnd, at, equal, eq)
			off += width
			if f.union {
				break
			}
		}
		result := p.compareExchange(at, equal, func() { p.copyRecord(r, desired, at) }, func() { p.copyRecord(expected, old, at) })
		return atomicResult{value: result}
	}
	return atomicResult{value: -1, record: old}
}

func atomicUpdate(op Operation) string {
	switch op {
	case OpAdd:
		return "+"
	case OpSub:
		return "-"
	case OpMul:
		return "*"
	case OpAnd:
		return "&"
	case OpOr:
		return "|"
	case OpXor:
		return "^"
	case OpShl:
		return "<<"
	case OpShr:
		return ">>"
	case OpDiv:
		return "/"
	case OpMod:
		return "%"
	}
	panic("invalid atomic update")
}
