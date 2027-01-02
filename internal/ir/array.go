package ir

import (
	"math/bits"
	"slices"

	"github.com/addrummond/djnz51/internal/parse"
)

const maxObjectSize = 65535

func (p *frontend) arrayBound(d *declaration, extern bool, ops []dimension, init *parse.Initializer, attr string) int {
	if d.elementSize() == 0 || d.hasFlexibleMember() {
		p.fail(d.pos, "expected an integer or struct array")
		return 0
	}
	limit := maxObjectSize
	if (p.actionPlan == nil || d.static || extern) && d.codeEligible() && attr != "xdata" {
		limit = maxCodeObject
	}
	kind := "array"
	if d.table {
		kind, limit = "table", tableLimit(attr)
	}
	n := 1
	infer := len(ops) > 0 && ops[0].missing()
	var dims []int
	for j, op := range ops {
		size := 1
		if j != 0 || !infer {
			size = p.fixedBound(op, kind, limit)
		}
		if p.failed {
			return 0
		}
		if size > limit/d.elementSize()/n {
			p.fail(d.pos, "%s size exceeds %d bytes", kind, limit)
			return 0
		}
		n *= size
		if len(dims) >= 64 {
			p.fail(d.pos, "too many array dimensions")
			return 0
		}
		dims = append(dims, size)
	}
	if len(dims) > 1 {
		d.dims = dims
	}
	// Bounds precede the point of declaration. An enumerator in one
	// of them may have claimed the array's name in the same scope.
	if d.pos.Identifier() {
		scope, key := p.arrayScope(d.pos)
		if scope[key].enumerator {
			p.fail(d.pos, "conflicting declaration of %q", d.pos.Text)
			return 0
		}
	}
	if infer && extern && init == nil {
		d.incomplete = true
		return n
	}
	if infer {
		if init != nil && d.pos.Identifier() {
			// The name hides outer objects throughout the initializer. The
			// element type is known, but sizeof the array is still invalid.
			scope, key := p.arrayScope(d.pos)
			pending := *d
			pending.length, pending.incomplete = n, true
			pending.bindShape()
			scope[key] = pending
		}
		dims[0] = p.outerLength(*d, n, limit, init)
		n *= dims[0]
	}
	return n
}

func (p *frontend) arrayScope(id token) (map[string]declaration, string) {
	if len(p.scopes) > 0 {
		return p.scopes[len(p.scopes)-1], id.Text
	}
	return p.decls, p.fileKey(id)
}

// Indexing and pointer arithmetic both convert element counts to byte
// displacements. Convert before scaling so negative steps use unsigned
// modular arithmetic even when the index was signed.
func (p *lowerer) byteOffset(x int, element Type, at token) int {
	return p.scaledIndex(x, scalarSize(element), at)
}

func (p *lowerer) scaledIndex(x, width int, at token) int {
	return p.scaledIndexAs(x, width, Uint, at)
}

func (p *lowerer) scaledIndexAs(x, width int, offsetType Type, at token) int {
	if x < 0 {
		p.invalidPlan(at, "void pointer offset")
		return -1
	}
	if p.fn.Temps[x].real() {
		p.invalidPlan(at, "array index or pointer offset requires an integer")
		return -1
	}
	if width == 1 {
		if offsetType != Uint {
			return p.convert(x, offsetType, at)
		}
		return x
	}
	if op := &p.fn.Code[p.pc()-1]; op.Op == OpConst && op.Dst == x {
		op.Value = uint64(signedValue(op.Value, p.fn.Temps[x])) * uint64(width) & offsetType.mask()
		p.fn.Temps[x] = offsetType
		return x
	}
	x = p.convert(x, offsetType, at)
	// Longer shift chains can cost more than MUL AB, especially when
	// the index fits a byte and only a short displacement is consumed.
	if width != 2 && width != 4 && width != 8 {
		stride := p.value(offsetType, Inst{Op: OpConst, Value: uint64(width), Line: at.Line})
		return p.value(offsetType, Inst{Op: OpMul, X: x, Y: stride, Line: at.Line})
	}
	shift := p.value(Int, Inst{Op: OpConst, Value: uint64(bits.TrailingZeros(uint(width))), Line: at.Line})
	return p.value(offsetType, Inst{Op: OpShl, X: x, Y: shift, Line: at.Line})
}

func (d declaration) dimensions() []int {
	if len(d.dims) > 0 {
		return d.dims
	}
	if d.length > 0 {
		return []int{d.length}
	}
	return nil
}

// Recover one subscript from a checked location. Pointer addition already
// has the pointer on the left, even for i + a. Keep the original index
// expression so lowering evaluates it exactly once.
func arrayIndex(x *checkedExpr) (base, index *checkedExpr) {
	if x.kind == exIndex || x.kind == exSubrow && x.rowAction == selectRow {
		return x.left, x.right
	}
	if !(x.kind == exIndirect || x.kind == exSubrow && x.rowAction == dereferenceRow) {
		return nil, nil
	}
	p := x.left
	if len(p.effects) != 0 {
		return nil, nil
	}
	switch {
	case p.kind == exBinary && p.op == OpAdd:
		return p.left, p.right
	case p.kind == exSubrow && p.rowAction == addressRow:
		return p.left, p.right
	case p.kind == exSubrow || p.array != nil:
		// *a designates a[0].
		return p, &checkedExpr{kind: exLiteral, at: x.at, typ: Int}
	}
	return nil, nil
}

// Select a base-relative load/store only when all intermediate accesses
// are rows. A stored pointer requires a load and starts a new address.
func (p *lowerer) directIndex(x *checkedExpr) (*declaration, int) {
	at := x.at
	var indices []*checkedExpr
	for {
		a, index := arrayIndex(x)
		if a == nil || index == nil || len(a.effects) != 0 {
			return nil, -1
		}
		indices = append(indices, index)
		if a.kind != exSubrow {
			if a.array == nil || a.kind == exString || a.member != nil || a.literal != nil || len(indices) != len(a.array.dimensions()) {
				return nil, -1
			}
			slices.Reverse(indices)
			p.materializeName(a)
			off := p.indexOffset(*a.array, at, len(indices), func(k int) int { return p.lowerExpression(indices[k]) })
			return a.array, off
		}
		x = a
	}
}

func (p *lowerer) indexOffset(d declaration, id token, count int, index func(int) int) int {
	stride := d.objectSize()
	if d.length == 0 {
		stride = d.elementSize()
		for _, n := range d.dimensions() {
			stride *= max(n, 1)
		}
	}
	offset := -1
	for k, n := range d.dimensions()[:count] {
		x := index(k)
		if p.failed {
			return -1
		}
		if len(d.extents) > 0 && d.extents[k+1].slot != "" {
			x = p.binary(OpMul, id, p.convert(x, Uint, id), p.extentValue(d.extents[k+1], id))
		} else {
			if len(d.extents) > 0 {
				stride = d.extents[k+1].limit
			} else {
				stride /= max(n, 1)
			}
			x = p.promote(p.scaledIndex(x, stride, id), id)
		}
		if offset < 0 {
			offset = x
		} else {
			offset = p.binary(OpAdd, id, offset, x)
		}
	}
	return offset
}

func (p *frontend) fixedBound(op dimension, kind string, limit int) int {
	if op.saved != nil && op.saved.bound > 0 && op.saved.bound <= limit {
		return op.saved.bound
	}
	if o := op.op; o != nil && o.Bound != nil && !o.Static && len(o.Qualifiers) == 0 {
		x := p.checkExpression(o.Bound, 0)
		if x.scalar() && !x.typ.real() {
			v, t := p.constantTreeValue(x)
			n := uint64(signedValue(v, t))
			if n > 0 && n <= uint64(limit) {
				return int(n)
			}
		}
	}
	p.fail(op.at, "expected %s size in 1..%d", kind, limit)
	return 0
}
