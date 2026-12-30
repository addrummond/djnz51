package ir

func (p *lowerer) rowStride(row *declaration, x int, at token) int {
	e := row.extents[1]
	if e.slot != "" {
		return p.binary(OpMul, at, p.convert(x, p.pointerType(), at), p.extentValue(e, at))
	}
	return p.scaledIndexAs(x, e.limit, p.pointerType(), at)
}

// A single subscript selects an element. For an array of pointers
// the selected object is itself a pointer slot.
func (d declaration) elementPointer() lvalue {
	c, v := d.readOnly || d.table, d.volatile
	if d.stored != 0 {
		l := d.pointerSlot()
		l.layers = l.layers.add(c, v)
		return l
	}
	return lvalue{record: d.recordType(), source: d.source, stored: pointerQualifiers(c, v), pointee: d.pointedType(), atomicTarget: d.atomic}
}

func (p *frontend) arrayValue(d declaration, at token) *checkedExpr {
	return &checkedExpr{ctype: d.sourceType(), table: d.table, flow: d.name, kind: exName, at: at, typ: p.pointerType(), array: &d, pointer: d.arrayPointer(false)}
}

// The first dimension is consumed by array decay. Taking the address
// of the whole object instead retains every dimension in the stride.
func (d declaration) arrayPointer(whole bool) *lvalue {
	row := d
	row.dims = d.dimensions()
	if !whole && len(row.dims) <= 1 {
		l := d.elementPointer()
		return &l
	}
	if whole {
		row.dims = append([]int{1}, row.dims...)
		if len(row.extents) > 0 {
			row.extents = append([]extent{{}}, row.extents...)
		}
	}
	if len(row.extents) == 0 {
		row.fixedStrides()
	}
	return &lvalue{row: &row, record: d.recordType(), stored: pointerQualifiers(d.readOnly || d.table, d.volatile), source: d.source, pointee: d.pointedType(), atomicTarget: d.atomic}
}

func (row *declaration) fixedStrides() {
	row.extents = make([]extent, len(row.dims)+1)
	n := row.elementSize()
	for j := len(row.dims); j > 0; j-- {
		row.extents[j].limit = n
		n *= row.dims[j-1]
	}
}
