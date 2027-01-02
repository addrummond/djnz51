package ir

import "github.com/addrummond/djnz51/internal/parse"

// Only named objects can bypass address evaluation. A temporary can
// supply bytes for a member read but has no addressable C lvalue.
type recordCategory uint8

const (
	computedRecord recordCategory = iota
	namedRecord
	temporaryRecord
)

// A record expression has a layout and a recipe for finding or creating
// its storage. No address, subscript or initializer is evaluated here.
type checkedRecord struct {
	category        recordCategory
	cursor          *checkedExpr
	at              token
	object          declaration
	literal         *checkedLocal
	indices         []*checkedExpr
	base            *checkedExpr
	call, condition *checkedExpr
	lhs, rhs        *checkedRecord
	parent          *checkedRecord
	offset          int
	before          *checkedExpr
}

// A statement, comma operand or cast to void can discard any result.
// Keep the record storage plan so calls and copies still run exactly once.
func (p *frontend) discardable(e *parse.Expr, depth int) *checkedExpr {
	if e == nil || depth >= 512 || p.failed {
		return nil
	}
	if e.Kind == parse.ExprComma {
		left, right := p.discardable(e.Left, depth+1), p.discardable(e.Right, depth+1)
		if left == nil || right == nil {
			return nil
		}
		return &checkedExpr{kind: exComma, at: e.At, left: left, right: right, typ: Void, ctype: &sourceType{scalar: Void}}
	}
	if x := p.checkExpression(e, depth); x != nil {
		return x
	}
	return p.discardRecord(e, depth)
}

func (p *frontend) discardRecord(e *parse.Expr, depth int) *checkedExpr {
	if r := p.checkRecord(e, depth); r != nil {
		return &checkedExpr{kind: exDiscardRecord, at: e.At, record: r, typ: Void, ctype: &sourceType{scalar: Void}}
	}
	return nil
}

func (p *frontend) checkRecord(e *parse.Expr, depth int) *checkedRecord {
	if e == nil || p.failed || depth >= 512 {
		return nil
	}
	r := &checkedRecord{at: e.At}
	switch e.Kind {
	case parse.ExprVAArg:
		t := p.namedType(e.TypeName)
		if t == nil || t.kind != cRecord {
			return nil
		}
		r.cursor = p.checkCursor(e.Left, true)
		if r.cursor == nil {
			return nil
		}
		r.object = t.record.layout()
		r.object.readOnly = true
		r.category = temporaryRecord
	case parse.ExprComma:
		r.before = p.discardable(e.Left, depth+1)
		if r.before == nil {
			return nil
		}
		r.rhs = p.checkRecord(e.Right, depth+1)
		if r.rhs == nil {
			return nil
		}
		r.object = r.rhs.object
		r.object.length = 0
		r.object.readOnly = true
		r.category = temporaryRecord
	case parse.ExprMember:
		var m recordMember
		r.parent, m = p.memberLocation(e, depth+1)
		if r.parent == nil || m.typ.kind != cRecord {
			return nil
		}
		r.offset = m.offset
		r.object = p.typeDeclaration(m.typ, e.At)
		r.object.register = r.parent.object.register
		if r.parent.category == temporaryRecord {
			r.category = temporaryRecord
		}
	case parse.ExprGeneric:
		if a := p.selectAssociation(e, depth+1); a != nil {
			defer p.enterSelection(a)()
			return p.checkRecord(a.Value, depth+1)
		}
		return nil
	case parse.ExprCompound:
		r.literal = p.compoundPlan(e)
		if r.literal == nil {
			return nil
		}
		r.object = r.literal.object
	case parse.ExprCall:
		r.call = p.checkCall(e, depth+1, true)
		if r.call == nil {
			return nil
		}
		if a := r.call.atomic; a != nil {
			if a.result.tag == "" {
				return nil
			}
			r.object = a.result.layout()
		} else {
			r.object = r.call.call.recordType().layout()
		}
		r.object.readOnly = true
		r.category = temporaryRecord
	case parse.ExprSelect, parse.ExprAssign:
		if e.Kind == parse.ExprSelect {
			r.condition = p.checkExpression(e.Left, depth+1)
			if r.condition == nil || r.condition.typ == Void {
				return nil
			}
			r.lhs = p.checkRecord(e.Middle, depth+1)
		} else {
			if e.At.Text != "=" {
				return nil
			}
			r.lhs = p.checkRecord(e.Left, depth+1)
			if r.lhs == nil || r.lhs.object.immutableRecord() {
				return nil
			}
		}
		if r.lhs == nil {
			return nil
		}
		r.rhs = p.checkRecord(e.Right, depth+1)
		if r.rhs == nil || !r.lhs.object.recordType().matches(r.rhs.object.recordType()) {
			return nil
		}
		r.object = r.lhs.object
		r.object.length = 0
		r.object.readOnly = true
		r.category = temporaryRecord
	case parse.ExprName:
		if e.At.Text == "__func__" {
			return nil
		}
		d, ok := p.lookup(e.At)
		if !ok || d.alias || d.function || d.target != "" || d.stored != 0 || d.length != 0 {
			return nil
		}
		r.object = d
		r.category = namedRecord
	case parse.ExprIndex, parse.ExprPrefix:
		if e.Kind == parse.ExprPrefix && e.At.Text != "*" {
			return nil
		}
		return p.recordIndirection(e.At, e.Left, e.Right, depth, false)

	default:
		return nil
	}
	if r.object.tag == "" || incompleteFields(r.object.fields) || r.object.length != 0 && len(r.indices) == 0 {
		return nil
	}
	return r
}

func (p *lowerer) lowerRecord(r *checkedRecord) recordRef {
	ref := p.lowerRecordDesignator(r)
	if ref.d.atomic != 0 && !p.failed {
		tmp := p.recordTemp(ref.d.recordType(), r.at)
		p.copyRecord(tmp, ref, r.at)
		return tmp
	}
	return ref
}

func (p *lowerer) lowerRecordDesignator(r *checkedRecord) recordRef {
	if p.failed {
		return recordRef{}
	}
	d, at := r.object, r.at
	switch {
	case r.cursor != nil:
		return recordRef{d, p.lowerVAArg(p.lowerPlace(r.cursor), p.pointerType(), nil, at)}
	case r.before != nil:
		p.lowerExpression(r.before)
		return p.lowerRecord(r.rhs)
	case r.parent != nil:
		ptr := p.subobjectAddress(r.parent, r.offset, at)
		if len(r.indices) > 0 {
			delta := p.indexOffset(d, at, len(r.indices), func(i int) int { return p.lowerExpression(r.indices[i]) })
			ptr = p.binary(OpAdd, at, ptr, delta)
			d.length, d.dims = 0, nil
		}
		return recordRef{d, ptr}
	case r.call != nil:
		if r.call.atomic != nil {
			return p.lowerAtomic(r.call).record
		}
		dst := p.recordTemp(d.recordType(), at)
		p.lowerCall(r.call, p.recordBase(dst, at))
		return dst
	case r.condition != nil:
		dst := p.recordTemp(d.recordType(), at)
		no := p.lowerTest(r.condition)
		p.copyRecord(dst, p.lowerRecord(r.lhs), at)
		done := p.emit(Inst{Op: OpJmp, Line: at.Line})
		p.patch(no...)
		p.copyRecord(dst, p.lowerRecord(r.rhs), at)
		p.patch(done)
		return dst
	case r.lhs != nil:
		dst := p.lowerRecordDesignator(r.lhs)
		p.copyRecord(dst, p.lowerRecord(r.rhs), at)
		return dst
	case r.literal != nil:
		d = p.lowerLiteral(r.literal)
	case r.base != nil:
		ptr := p.lowerExpression(r.base)
		if len(r.indices) > 0 {
			off := p.storedStep(p.lowerExpression(r.indices[0]), *r.base.pointer, at)
			ptr = p.convert(p.binary(OpAdd, at, ptr, off), p.pointerType(), at)
		}
		return recordRef{d, ptr}
	case len(r.indices) > 0:
		off := p.indexOffset(d, at, len(r.indices), func(i int) int { return p.lowerExpression(r.indices[i]) })
		if d.length == 1 {
			off = -1
		}
		d.length = 0
		d.dims = nil
		return recordRef{d, off}
	}
	return directRecord(d)
}

// Only named record bases and specialized formals need special handling.
// Runtime pointers use the same checked locations as other pointer values.
type checkedRecordPointer struct {
	target    *checkedRecord
	parameter int
}

// Taking the address of a named record requires its identity, even
// when its fields are unavailable. Keep value access and sizeof subject
// to completeness at the point of use.
func (p *frontend) addressedRecord(e *parse.Expr, depth int) *checkedRecord {
	if e.Kind == parse.ExprIndex {
		return p.recordIndirection(e.At, e.Left, e.Right, depth, true)
	}
	if e.Kind == parse.ExprName {
		if d, ok := p.lookup(e.At); ok && !d.function && !d.alias && d.length == 0 && incompleteFields(d.fields) {
			r := &checkedRecord{at: e.At, object: d, category: namedRecord}
			p.module.forwardAddresses = append(p.module.forwardAddresses, r)
			return r
		}
	}
	return p.checkRecord(e, depth)
}

func (p *lowerer) lowerRecordPointer(x *checkedExpr) int {
	a := x.recordArg
	if a.parameter >= 0 {
		return p.recordParamValue(a.parameter, x.at)
	}
	ref := p.lowerRecordDesignator(a.target)
	if ref.d.length > 1 {
		ref.offset = p.value(Byte, Inst{Op: OpConst, Line: x.at.Line})
	}
	return p.recordBase(ref, x.at)
}

func (p *frontend) recordIndirection(at token, base, subscript *parse.Expr, depth int, addressOnly bool) *checkedRecord {
	r := &checkedRecord{at: at}
	a := p.checkExpression(base, depth+1)
	var index *checkedExpr
	if subscript != nil {
		index = p.checkExpression(subscript, depth+1)
		a, index = pointerOperands(a, index)
		if !index.scalar() || index.typ.real() {
			return nil
		}
		r.indices = []*checkedExpr{index}
	}
	if a == nil || a.pointer == nil {
		return nil
	}
	slot := a.pointer
	if slot.record.tag == "" || slot.layers != "" || slot.row != nil {
		return nil
	}
	// Dereferencing a known record address recovers the complete
	// location, including any subscript or compound literal effects.
	if index == nil && a.recordArg != nil && a.recordArg.target != nil && a.ctype.kind == cPointer {
		return a.recordArg.target
	}
	// Only array decay starts at offset zero. A pointer to an indexed
	// record must evaluate its own base before applying another index.
	// &a[i] forms a pointer and can reach one past a scalarized record.
	// Keep its displacement even when every valid member access uses a[0].
	if a.array != nil && a.recordArg != nil && index != nil && !(addressOnly && a.array.length == 1) {
		r.object = *a.array
		if r.object.length == 1 && index.kind == exLiteral && index.bits != 0 {
			p.fail(at, "single-element struct array requires index zero")
			return nil
		}
	} else {
		r.base = a
		r.object = slot.record.layout()
		r.object.atomic = slot.atomicTarget
		r.object.readOnly = slot.stored.constant()
		r.object.volatile = slot.stored.volatile()
	}

	if incompleteFields(r.object.fields) {
		return nil
	}
	return r
}
