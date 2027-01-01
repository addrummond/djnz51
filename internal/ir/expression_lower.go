package ir

import "strings"

// Only lowering creates temporaries or touches the control-flow graph.
// Compute an indexed address once, before either half of a compound update.
func (p *lowerer) lowerPlace(x *checkedExpr) lvalue {
	if x.literal != nil {
		d := p.lowerLiteral(x.literal)
		l := *x.place
		l.name = d.name
		return l
	}
	if x.member != nil {
		return p.lowerMember(x)
	}
	if x.place != nil {
		if a := x.recordArg; a != nil && a.parameter >= 0 {
			// Mutation or address-taking needs a private, full-width slot.
			p.addresses.require(formal(p.signature.name, a.parameter))
		}
		return *x.place
	}
	a := x.left
	if d, off := p.directIndex(x); d != nil {
		if d.stored != 0 {
			l := *x.pointer
			l.index, l.name = off, d.name
			return l
		}
		return lvalue{name: d.name, index: off, typ: d.typ, boolean: d.boolean, source: d.source, atomic: d.atomic}
	}
	ptr := p.lowerExpression(a)
	if x.kind == exIndex {
		index := p.lowerExpression(x.right)
		index = p.storedStep(index, *a.pointer, x.at)
		ptr = p.binary(OpAdd, x.at, ptr, index)
	}
	kind := a.pointer.stored
	if a.base != "" {
		ptr = p.promote(ptr, x.at)
		kind = 0
	} else {
		ptr = p.convert(ptr, p.pointerType(), x.at)
	}
	if a.pointer.layers != "" {
		l := *x.pointer
		l.index, l.name = ptr, a.base
		return l
	}
	l := pointedValue(a.pointer.pointee, a.base, ptr, kind)
	l.atomic = a.pointer.atomicTarget
	l.volatileSlot = a.pointer.stored.volatile()
	return l
}

func (p *lowerer) lowerExpression(x *checkedExpr) int {
	if p.failed {
		return -1
	}
	p.lowerTypeEffects(x.effects)
	if p.failed {
		return -1
	}
	if x.atomic != nil {
		return p.lowerAtomic(x).value
	}
	if x.recordArg != nil {
		return p.lowerRecordPointer(x)
	}
	t := x.at
	a, b := x.left, x.right
	if x.kind == exSubrow {
		addr := p.lowerExpression(a)
		if b == nil {
			return addr
		}
		off := p.rowStride(a.pointer.row, p.lowerExpression(b), t)
		addr = p.binary(OpAdd, t, addr, off)
		if x.base != "" {
			return p.convert(addr, Byte, t)
		}
		return p.convert(addr, p.pointerType(), t)
	}
	if x.kind == exFunction {
		return p.lowerCallback(x, "")
	}
	if a != nil && x.kind == exAssign && x.op == OpStore && (a.cb != nil || a.ctype.containsCallback()) {
		l := p.lowerPlace(a)
		return p.store(l, p.lowerCallback(b, a.flow), t)
	}
	if a != nil && a.cb != nil && x.kind == exBinary && (x.op == OpEq || x.op == OpNe) {
		return p.binary(x.op, t, p.lowerCallback(a, ""), p.lowerCallback(b, ""))
	}
	if x.array != nil && x.literal != nil {
		d := p.lowerLiteral(x.literal)
		return p.address(d.storageBase(), p.value(Byte, Inst{Op: OpConst, Line: t.Line}), t)
	}
	if x.array != nil && x.member != nil {
		return p.subobjectAddress(x.member.record, x.member.offset, x.at)
	}
	if x.array != nil && x.kind != exString {
		p.materializeName(x)
		zero := p.value(Byte, Inst{Op: OpConst, Line: t.Line})
		if x.base == "" {
			return p.address(x.array.storageBase(), zero, t)
		}
		return zero
	}
	if x.constexpr {
		return p.value(x.typ, Inst{Op: OpConst, Value: x.bits, Line: t.Line})
	}
	if x.hasLocation() {
		l := p.lowerPlace(x)
		if a != nil && a.table && l.name != "" {
			return p.value(l.typ, Inst{Op: OpLookup, Name: l.name, X: l.index, Line: a.at.Line})
		}
		return p.load(l, t)
	}
	switch x.kind {
	case exCheckedInteger:
		return p.checkedInteger(x)
	case exIRQSave:
		return p.atomicBarrier(t, "irq_save", "enter", seqOrder, -1)
	case exIRQRestore:
		enabled := p.lowerExpression(a)
		if a.ctype.scalar != boolPointee {
			enabled = p.boolean(enabled, t)
		}
		return p.atomicBarrier(t, "irq_restore", "leave", seqOrder, p.convert(enabled, Byte, t))
	case exParity, exTestAndClear:
		return p.bitIntrinsic(x)
	case exHalt:
		p.trap(t.Line, HaltTrap)
		return -1
	case exNop:
		p.emit(Inst{Op: OpNop, Dst: -1, Line: t.Line})
		return -1
	case exAssert:
		text := string(x.stringArg)
		no := p.lowerTest(a)
		if p.failed {
			return -1
		}
		ok := p.emit(Inst{Op: OpJmp, Line: t.Line})
		p.patch(no...)
		if b != nil {
			p.lowerExpression(b)
		}
		text = strings.NewReplacer("\n", `\n`, "\r", `\r`).Replace(text)
		p.trap(t.Line, "assert("+text+")")
		p.patch(ok)
		return -1
	case exVAArg:
		return p.lowerVAArg(p.lowerPlace(x.cursor), x.typ, x.ctype, t)
	case exSize:
		return p.extentValue(x.size, t)
	case exString:
		base := poolString(&p.program.Tables, x)
		return p.address(base, p.value(Byte, Inst{Op: OpConst, Line: t.Line}), t)
	case exLiteral:
		return p.value(x.typ, Inst{Op: OpConst, Value: x.bits, Line: t.Line})
	case exCall:
		return p.lowerCall(x, -1)
	case exCast:
		// An erased pointer can copy a selector's representation between
		// slots without any typed callback assignment.
		if x.pointer != nil && !x.ctype.containsCallback() {
			p.eraseCallbackAddress(a)
		}
		v := p.lowerExpression(a)
		if a.pointer != nil {
			v = p.address(a.base, v, t)
		}
		if x.typ == Void {
			return -1
		}
		if x.pointer != nil && !p.failed {
			return p.value(p.pointerType(), Inst{Op: OpConv, X: v, Line: t.Line, IntToPtr: a.pointer == nil})
		}
		if x.boolean {
			v = p.boolean(v, t)
		}
		return p.convert(v, x.typ, t)
	case exDiscardRecord:
		p.lowerRecord(x.record)
		return -1
	case exComma:
		p.lowerExpression(a)
		return p.lowerExpression(b)
	case exSelect:
		// A comparison of ordinary scalar names has no observable effects.
		// Identical arms still undergo conditional integer promotion.
		plain := func(v *checkedExpr) bool {
			return v != nil && v.kind == exName && v.place != nil && v.place.index < 0 && !v.place.volatileSlot && v.place.atomic == 0 && v.pointer == nil && v.cb == nil && len(v.effects) == 0
		}
		if plain(b) && plain(x.third) && b.place.name == x.third.place.name && a.kind == exBinary && len(a.effects) == 0 && plain(a.left) && plain(a.right) {
			switch a.op {
			case OpEq, OpNe, OpLt, OpLe, OpGt, OpGe:
				return p.convert(p.lowerExpression(b), max(Int, b.typ), t)
			}
		}
		if x.ctype.containsCallback() && x.third.flow != "" && b.flow != "" {
			p.callbacks.alias(p.fn.Name, x.third.flow, b.flow)
		}
		no := p.lowerTest(a)
		arm := func(v *checkedExpr) int {
			value := p.lowerExpression(v)
			if x.pointer != nil {
				return p.address(v.base, value, v.at)
			}
			return value
		}
		return p.mergeConditional(t, no, arm(x.third), false, func() int { return arm(b) })
	case exAssign:
		l := p.lowerPlace(a)
		if x.op == OpStore {
			if a.pointer != nil && a.base != "" {
				p.addresses.require(a.base)
			}
			v := p.lowerExpression(b)
			if b.pointer != nil {
				p.eraseCallbackAddress(b)
				v = p.address(b.base, v, b.at)
			}
			return p.store(l, v, a.at)
		}

		if l.atomic != 0 {
			return p.atomicScalar(l, a.at, atomicUpdate(x.op), x.op, p.lowerExpression(b), -1, seqOrder, false)
		}
		old := p.load(l, a.at)
		rhs := p.lowerExpression(b)
		if a.pointer != nil {
			rhs = p.storedStep(rhs, l, t)
		}
		return p.store(l, p.binary(x.op, t, old, rhs), a.at)
	case exAddress:
		switch a.kind {
		case exName, exMember, exCompound:
			if x.base != "" {
				return p.value(Byte, Inst{Op: OpConst, Line: t.Line})
			}
			if a.base != "" {
				p.addresses.require(a.base)
			}
			l := p.lowerPlace(a)
			if l.index >= 0 {
				if l.name == "" {
					return l.index
				}
				return p.indexedAddress(l.name, l.index, t)
			}
			return p.address(l.name, p.value(Byte, Inst{Op: OpConst, Line: t.Line}), t)
		case exIndirect:
			return p.lowerExpression(a.left)
		case exIndex:
			if d, offset := p.directIndex(a); d != nil {
				if a.left.base == "" {
					return p.address(d.name, offset, a.at)
				}
				return p.convert(offset, Byte, t)
			}
			return p.pointerOffset(a.left, a.right, x.base, OpAdd, a.at)
		default:
			panic("missing address plan")
		}
	case exUpdate, exPostUpdate:
		l := p.lowerPlace(a)
		post := x.kind == exPostUpdate
		if a.pointer != nil {
			return p.advancePointer(l, a.at, t, x.op, post)
		}

		if l.atomic != 0 {
			one := p.value(Int, Inst{Op: OpConst, Value: 1, Line: t.Line})
			return p.atomicScalar(l, a.at, atomicUpdate(x.op), x.op, one, -1, seqOrder, post)
		}
		old := p.load(l, a.at)
		one := p.value(Int, Inst{Op: OpConst, Value: 1, Line: t.Line})
		next := p.store(l, p.binary(x.op, t, old, one), a.at)
		if post {
			return old
		}
		return next
	case exUnary:
		if x.op == OpSub && !x.typ.real() {
			z := p.value(Int, Inst{Op: OpConst, Line: t.Line})
			return p.binary(x.op, t, z, p.lowerExpression(a))
		}
		v := p.lowerExpression(a)
		if x.op == OpSub {
			sign := p.value(x.typ, Inst{Op: OpConst, Value: x.typ.signBit(), Line: t.Line})
			return p.value(x.typ, Inst{Op: OpXor, X: v, Y: sign, Line: t.Line})
		}
		if a.pointer != nil {
			v = p.address(a.base, v, t)
		} else if !a.typ.real() {
			v = p.promote(v, t)
		}
		if x.op == OpAdd {
			return v
		}
		var mask uint64
		if x.op == OpXor {

			mask = x.typ.mask()
		}
		if p.failed {
			return -1
		}
		return p.binary(x.op, t, v, p.value(p.fn.Temps[v], Inst{Op: OpConst, Value: mask, Line: t.Line}))
	case exBinary:
		if x.logic != 0 {
			no := p.lowerTest(x)
			bit := func(v uint64) int { return p.value(Int, Inst{Op: OpConst, Value: v, Line: t.Line}) }
			return p.mergeConditional(t, no, bit(1), true, func() int { return bit(0) })
		}
		if a.pointer != nil && b.pointer != nil {
			left := p.address(a.base, p.lowerExpression(a), a.at)
			right := p.address(b.base, p.lowerExpression(b), b.at)
			if x.op == OpSub {
				return p.pointerDifference(*a.pointer, left, right, t)
			}
			return p.binary(x.op, t, left, right)
		}
		if x.pointer != nil {
			return p.pointerOffset(a, b, x.base, x.op, t)
		}
		left, right := p.lowerExpression(a), p.lowerExpression(b)
		return p.lowerArithmetic(x.op, t, left, right, x.arithmetic)
	}
	panic("unchecked expression")
}

func (p *lowerer) lowerTest(x *checkedExpr) []int {
	if p.failed {
		return nil
	}
	if x.kind == exBinary {
		switch x.logic {
		case andThen:
			no := p.lowerTest(x.left)
			return append(no, p.lowerTest(x.right)...)
		case orElse:
			no := p.lowerTest(x.left)
			skip := p.emit(Inst{Op: OpJmp, Line: x.at.Line})
			p.patch(no...)
			no = p.lowerTest(x.right)
			p.patch(skip)
			return no
		}
	}
	start := p.pc()
	v := p.lowerExpression(x)
	if p.failed {
		return nil
	}
	if x.pointer != nil {
		v = p.address(x.base, v, x.at)
	}
	if j := p.testValue(start, x.at, v); j >= 0 {
		return []int{j}
	}
	return nil
}

func (p *lowerer) lowerArithmetic(code Operation, op token, x, y int, types arithmeticTypes) int {
	if p.failed {
		return -1
	}
	if types.result == Void {
		p.invalidPlan(op, "operator %s requires integer operands", code)
		return -1
	}
	common := types.left
	x = p.convert(x, common, op)
	y = p.convert(y, types.right, op)
	if common.real() && code == OpSub {
		// Subtraction only changes the sign bit of the second addend.
		mask := p.value(common, Inst{Op: OpConst, Value: common.signBit(), Line: op.Line})
		y = p.value(common, Inst{Op: OpXor, X: y, Y: mask, Line: op.Line})
		code = OpAdd
	}
	return p.value(types.result, Inst{Op: code, X: x, Y: y, Line: op.Line})
}

func (p *lowerer) lowerCall(x *checkedExpr, result int) int {
	t, a := x.at, x.left
	d := x.call
	selector := -1
	if a != nil {
		// One erased slot may be called through several restored types.
		// Give each cast its own dispatch signature and incoming flow.
		key := ""
		if a.cb.cast {
			key = strings.TrimPrefix(d.name, "callback.")
		}
		selector = p.lowerCallback(a, key)
		p.callbacks.sites[d.name] = a.cb.sig
	}
	var args []int
	var bases []string
	for k, arg := range x.args[:len(d.params)] {
		if arg.record != nil {
			src := p.lowerRecord(arg.record)
			// Snapshot before evaluating any later arguments that could
			// change the source before the callee makes its own copy.
			if d.variadic || k+1 < len(d.params) {
				tmp := p.recordTemp(d.formalType(k).record, arg.at)
				p.copyRecord(tmp, src, arg.at)
				src = tmp
			}
			args = append(args, p.recordBase(src, arg.at))
			continue
		}
		if ptr := arg.recordArg; ptr != nil {
			dst := formal(d.name, k)
			var base string
			if d.formalType(k).record.tag != "" && d.params[k] == Byte {
				if ptr.parameter >= 0 && !p.fullParam(ptr.parameter) {
					base = formal(p.signature.name, ptr.parameter)
					p.addresses.forward(base, dst)
				} else if r := ptr.target; r != nil && r.category == namedRecord && !r.object.blockRecord() && !strings.HasPrefix(r.object.name, "@") {
					base = "&" + r.object.name
				}
			}
			if base != "" {
				if bases == nil {
					bases = make([]string, len(d.params))
				}
				bases[k] = base
			} else {
				p.addresses.require(dst)
				args = append(args, p.lowerRecordPointer(arg))
			}
			continue
		}
		if arg.kind == exString {
			if bases == nil {
				bases = make([]string, len(d.params))
			}
			base := poolString(&p.program.Tables, arg)
			off := p.value(Byte, Inst{Op: OpConst, Line: arg.at.Line})
			if p.wideBase(base) {
				off = p.address(base, off, arg.at)
				base = ""
			}
			args = append(args, p.bindPointerArgument(*d, k, bases, arg.at, base, off))
			continue
		}
		if d.formalType(k).callback != nil {
			args = append(args, p.lowerCallback(arg, formal(d.name, k)+".value"))
			continue
		}
		v := p.lowerExpression(arg)
		if arg.pointer != nil {
			p.eraseCallbackAddress(arg)
			if bases == nil {
				bases = make([]string, len(d.params))
			}
			v = p.bindPointerArgument(*d, k, bases, arg.at, arg.base, v)
			args = append(args, v)
			continue
		}
		if d.formalType(k).boolean {
			v = p.boolean(v, t)
		}
		args = append(args, p.convert(v, d.params[k], t))
	}
	if d.variadic {
		args = append(args, p.lowerVariadic(t, x.args[len(d.params):]))
	}
	if result >= 0 {
		args = append(args, result)
	}
	if selector >= 0 {
		args = append(args, selector)
	}
	return p.value(x.typ, Inst{Op: OpCall, Name: d.name, Args: args, Bases: bases, Line: t.Line})
}

func (p *lowerer) pointerOffset(a, b *checkedExpr, base string, op Operation, t token) int {
	left, right := p.lowerExpression(a), p.lowerExpression(b)
	result := p.binary(op, t, left, p.storedStep(right, *a.pointer, t))
	if base != "" {
		return p.convert(result, Byte, t)
	}
	return p.convert(result, p.pointerType(), t)
}

func (p *lowerer) materializeName(x *checkedExpr) {
	if !x.funcName {
		return
	}
	materializeFunctionName(&p.program.Tables, x)
}

func materializeFunctionName(tables *[]Table, x *checkedExpr) {
	for _, t := range *tables {
		if t.Name == x.array.name {
			return
		}
	}
	*tables = append(*tables, Table{Name: x.array.name, Data: x.stringArg})
}
