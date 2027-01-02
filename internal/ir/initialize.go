package ir

import (
	"slices"

	"github.com/addrummond/djnz51/internal/parse"
)

func (p *frontend) planInitializer(d declaration, n *parse.Initializer) initPlan {
	var plan initPlan
	if p.failed || n == nil {
		return plan
	}
	str := d.characterString(n)
	if !n.List && (d.length == 0 || str == nil) {
		if d.length != 0 || d.tag != "" {
			p.fail(n.At, "expected a braced initializer")
			return plan
		}
		return initPlan{writes: []initWrite{{kind: sourceValue, at: n.At}}, sources: map[int]*parse.Expr{0: n.Expr}, used: 1}
	}
	tree := d.initializerTree()
	plan.seen = make([]bool, tree.end)
	plan.table = d.table
	plan.writes = make([]initWrite, 0, tree.end)
	if str != nil && tree.characters != Void {
		p.initString(tree, str.Expr, &plan)
		plan.used = tree.end
	} else {
		plan.ordered = hasDefinition(n)
		plan.used = p.initList(tree, n, &plan)
	}
	if p.failed {
		return initPlan{}
	}
	// Compact live writes backwards, retaining their source evaluation order.
	live := slices.Clone(plan.seen)
	start := len(plan.writes)
	for _, w := range slices.Backward(plan.writes) {
		// A partially overridden record is evaluated once, before
		// the later writes that replace individual members.
		span := live[w.index:w.end()]
		if slices.Contains(span, true) {
			start--
			plan.writes[start] = w
			clear(span)
		}
	}
	plan.writes = plan.writes[start:]
	tree.omitted(plan.seen, func(i int) { plan.writes = append(plan.writes, initWrite{kind: omittedZero, index: i, at: d.pos}) })
	return plan
}

func (p *frontend) initialConstant(n *parse.Expr, at token) (uint64, Type) {
	x := p.checkExpression(n, 0)
	if !x.scalar() {
		p.fail(n.At, "expected integer constant expression")
		return 0, Void
	}
	v, t := p.constantAt(x, at)
	return uint64(signedValue(v, t)), t
}

// Return the scalar view and its byte offset from the start of the object.
func initSlot(d declaration, k int) (lvalue, int) {
	if d.callback != nil {
		l := d.pointerSlot()
		l.callback, l.callbackKey = d.callback, d.name
		return l, k * d.typ.Width()
	}
	if d.stored != 0 {
		return d.pointerSlot(), k * d.typ.Width()
	}
	if d.tag == "" {
		return lvalue{name: d.name, typ: d.typ, boolean: d.boolean, index: -1}, k * d.typ.Width()
	}
	n := len(d.fields)
	f := d.fields[k%n]
	l := memberSlot(f, d.name)
	if d.length > 1 || d.blockRecord() {
		l.name = d.name
	}
	return l, k/n*d.elementSize() + d.fieldOffset(k%n)
}

func (p *lowerer) localSlot(d declaration, k int) lvalue {
	l, offset := initSlot(d, k)
	if d.blockRecord() || d.length > 1 || d.length == 1 && d.tag == "" {
		l.index = p.value(Int, Inst{Op: OpConst, Value: uint64(offset), Line: d.pos.Line})
	}

	return l
}

func (p *frontend) checkWrites(d declaration, plan initPlan) bool {
	writes := plan.writes
	complete := true
	for i := range writes {
		w := &writes[i]
		if w.kind != sourceValue {
			continue
		}
		e := plan.sources[w.index]
		l, _ := initSlot(d, w.index)
		p.completeSlot(&l)
		x := p.assignmentValue(p.checkExpression(e, 0), l, "initializer")
		if x == nil && !p.failed {
			p.fail(w.at, "incompatible initializer")
		}
		w.checked = x
		complete = complete && x != nil
	}
	return complete
}

func (p *lowerer) lowerWrites(d declaration, writes []initWrite) {
	if p.failed {
		return
	}
	// Establish the backing bytes before the first masked bit-field store.
	for n := range max(1, d.length) {
		for k, f := range d.fields {
			if f.bits.width != 0 && f.storageType() != Void {
				l := p.localSlot(d, n*len(d.fields)+k).backingUnit()
				p.store(l, p.value(Int, Inst{Op: OpConst, Line: d.pos.Line}), d.pos)
			}
		}
	}
	for _, w := range writes {
		if p.failed {
			return
		}
		if w.kind == recordValue {
			src := p.lowerRecord(w.record)
			_, offset := initSlot(d, w.index)
			off := p.value(Uint, Inst{Op: OpConst, Value: uint64(offset), Line: w.at.Line})
			dst := recordRef{d: src.d.recordType().layout(), offset: p.address(d.storageBase(), off, w.at)}
			p.copyRecord(dst, src, w.at)
			continue
		}
		l := p.localSlot(d, w.index)
		var x int
		switch {
		case w.kind != sourceValue:
			typ := Int
			if w.kind == knownUnit && !l.typ.IsByte() {
				typ = l.typ
			}
			x = p.value(typ, Inst{Op: OpConst, Value: uint64(w.raw), Line: w.at.Line})
		case l.callback != nil:
			x = p.lowerCallback(w.checked, l.callbackKey)
		default:
			x = p.lowerExpression(w.checked)
			if l.stored != 0 {
				p.eraseCallbackAddress(w.checked)
				x = p.address(w.checked.base, x, w.checked.at)
			}
		}
		if !p.failed {
			p.store(l, x, d.pos)
		}
	}
}

func (p *frontend) initialBytes(d declaration, init *parse.Initializer) []byte {
	return p.staticBytes(d, p.planInitializer(d, init))
}

func (p *frontend) staticBytes(d declaration, plan initPlan) []byte {
	data := make([]byte, d.objectSize())
	start := len(p.module.Addresses)
	for _, w := range plan.writes {
		if p.failed {
			break
		}
		if w.kind == recordValue {
			p.fail(w.at, "expected constant initializer")
			return nil
		}
		k := w.index
		n := plan.sources[k]
		source := w.kind == sourceValue
		l, offset := initSlot(d, k)
		p.completeSlot(&l)
		if d.codeEligible() && l.bits.width == 0 && !d.union() {
			p.recordInitializer(d.name, offset, w)
		}
		// An overriding union initializer can replace part or all of a
		// symbolic address. Startup must not patch over the final bytes.
		if len(p.module.Addresses) > start {
			width := l.typ.Width()
			if l.bits.width != 0 {
				width = l.bits.storage.Width()
			}
			addrs := p.module.Addresses
			keep := slices.DeleteFunc(addrs[start:], func(r AddressInit) bool {
				return r.Destination == d.name && r.Offset < offset+width && offset < r.Offset+p.pointerType().Width()
			})
			p.module.Addresses = addrs[:start+len(keep)]
		}
		v := uint64(w.raw)
		if source && l.stored != 0 {
			v = p.staticPointer(d, l, offset, n, w.checked, w.at)
		} else if source && l.callback != nil {
			v = p.callbackTarget(n, l.callback, l.callbackKey, w.checked, w.at)
		} else if source {
			var raw uint64
			var t Type
			if l.boolean && w.checked == nil {
				w.checked = p.assignmentValue(p.checkExpression(n, 0), l, "initializer")
				if !w.checked.scalar() {
					p.fail(w.at, "expected scalar initializer")
					return nil
				}
			}
			if w.checked != nil {
				x := w.checked
				// A symbolic object address is non-null independent of placement.
				if l.boolean && x.kind == exCast && x.boolean && x.left.pointer != nil && p.addressConstant(&AddressInit{}, x.left, false) {
					raw, t = 1, Byte
				} else {
					raw, t = p.constantAt(x, w.at)
				}
			} else {
				raw, t = p.initialConstant(n, w.at)
			}
			v = uint64(signedValue(raw, t))
			if t.real() && l.boolean {
				v &= t.signBit() - 1
			} else if t.real() || l.typ.real() {
				v = uint64(realConvert(int64(v), t, l.typ))
			}
		}

		if l.boolean && v != 0 {
			v = 1
		}
		typ := l.typ
		if l.bits.width != 0 {
			v = d.fields[k%len(d.fields)].initialBits(v)
			typ = l.bits.storage
		}
		mask := ^uint64(0)
		if l.bits.width != 0 {
			mask = l.bits.mask() << l.bits.shift
		}
		for n := range typ.Width() {
			data[offset+n] &^= byte(mask >> (8 * n))
			data[offset+n] |= byte(v >> (8 * n))
		}
	}
	return data
}

func (p *frontend) globalValue(object *declaration, n *parse.Initializer) {
	if n == nil {
		return
	}
	d := *object
	if d.constexpr {
		plan := p.planInitializer(d, n)
		p.constantWrites(object, plan)
		if !p.failed {
			p.saveInitial(d, p.staticBytes(d, plan))
		}
		return
	}
	if d.tag != "" && d.length == 0 && n.Expr != nil && n.Expr.Kind == parse.ExprCompound {
		spec := p.resolveSpec(&n.Expr.TypeName.Specifiers)
		if len(n.Expr.TypeName.Abstract.Ops) != 0 || !d.recordType().matches(spec.recordType()) {
			p.fail(d.pos, "incompatible aggregate literal")
			return
		}
		n = n.Expr.Init
	}
	p.saveInitial(d, p.initialBytes(d, n))
}

func (p *frontend) saveInitial(d declaration, data []byte) {
	if !slices.ContainsFunc(data, func(v byte) bool { return v != 0 }) && !slices.ContainsFunc(p.module.Addresses, func(r AddressInit) bool { return r.Destination == d.name }) {
		return
	}
	if p.module.Initial == nil {
		p.module.Initial = map[string][]byte{}
	}
	p.module.Initial[d.name] = data
}

func (p *frontend) completeSlot(l *lvalue) {
	l.ctype = p.completeTags(l.ctype)
	if l.record.tag != "" && (len(l.record.fields) == 0 || incompleteFields(l.record.fields)) {
		l.record.fields = p.tags[l.record.tag]
	}
}
