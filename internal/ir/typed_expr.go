package ir

// Source types retain the layers erased by lowering. A pointer to an
// array has a different stride from a pointer to its first element.
type cKind uint8

const (
	cScalar cKind = iota
	cRecord
	cArray
	cPointer
	cFunction
)

type sourceType struct {
	enumeration bool
	effects     []typeEffect
	kind        cKind
	atomic      atomicKind
	signature   *declaration
	scalar      Type
	vaList      bool
	source      sourceKind
	qualifiers  pointerKind
	element     *sourceType
	bound       int
	star        bool // Prototype-scope [*], with no expression to evaluate.
	boundValue  *checkedExpr
	runtime     extent
	record      structParam
}

// Array and function conversion removes exactly one outer constructor.
// In particular, a matrix decays to a pointer to its first row.
func (t *sourceType) decay() *sourceType {
	switch t.kind {
	case cArray:
		return t.element.pointer()
	case cFunction:
		return t.pointer()
	}
	return t
}

func (t *sourceType) compatible(u *sourceType) bool { return anonymousRecords(nil).compatible(t, u) }

func (r anonymousRecords) compatible(t, u *sourceType) bool {
	if t == u {
		return true
	}
	if t == nil || u == nil || t.kind != u.kind || t.atomic != u.atomic || (t.qualifiers^u.qualifiers)&restrictPointer != 0 || t.qualifiers.constant() != u.qualifiers.constant() || t.qualifiers.volatile() != u.qualifiers.volatile() {
		return false
	}
	switch t.kind {
	case cArray:
		return (t.bound == u.bound || t.bound == 0 || u.bound == 0 || t.runtime.count != "" || u.runtime.count != "" || t.boundValue != nil || u.boundValue != nil) && r.compatible(t.element, u.element)
	case cPointer:
		return r.compatible(t.element, u.element)
	case cFunction:
		if !r.compatible(t.element, u.element) {
			return false
		}
		a, b := t.signature, u.signature
		if a == nil || b == nil {
			return a == b
		}
		if a.unspecified || b.unspecified {
			return !a.variadic && !b.variadic && a.defaultPromoted() && b.defaultPromoted()
		}
		if a.variadic != b.variadic || len(a.params) != len(b.params) {
			return false
		}
		for k := range a.params {
			if !r.compatible(unqualifiedValue(a.formalType(k).ctype), unqualifiedValue(b.formalType(k).ctype)) {
				return false
			}
		}
		return true
	case cRecord:
		return r.matches(t.record, u.record)
	}
	return t.scalar == u.scalar && t.source == u.source
}

// C11 6.2.7p3 prefers a constant size, then a specified VLA,
// then an incomplete array.
func (t *sourceType) preferArrayBound(u *sourceType) bool {
	return t.kind == cArray && u.kind == cArray && completeObject(u) &&
		(!completeObject(t) || t.variableArray() && !u.variableArray())
}

func (t *sourceType) composite(u *sourceType) *sourceType {
	if t == nil || u == nil || t.kind != u.kind {
		return t
	}
	if t.kind == cFunction && t.signature.unspecified {
		return u
	}
	v := *t
	if t.preferArrayBound(u) {
		v.bound, v.boundValue, v.runtime = u.bound, u.boundValue, u.runtime
	}
	if t.kind == cRecord && incompleteFields(t.record.fields) {
		return u
	}
	v.element = t.element.composite(u.element)
	return &v
}

func (t *sourceType) size(pointerType Type) int {
	switch t.kind {
	case cPointer:
		if t.element.kind == cFunction {
			return Uint.Width()
		}
		return pointerType.Width()
	case cArray:
		size := t.element.size(pointerType)
		if size != 0 && t.bound > maxObjectSize/size {
			return maxObjectSize + 1
		}
		return t.bound * size
	case cRecord:
		return t.record.layout().elementSize()
	}
	return t.scalar.Width()
}

func (t *sourceType) pointer() *sourceType { return &sourceType{kind: cPointer, element: t} }

func (t *sourceType) array(dims []int, sizes []extent) *sourceType {
	for j := len(dims) - 1; j >= 0; j-- {
		t = &sourceType{kind: cArray, element: t, bound: dims[j]}
		if j < len(sizes) {
			t.runtime = sizes[j]
		}
	}
	return t
}

func (t *sourceType) leaf() *sourceType {
	for t != nil && t.kind == cArray {
		t = t.element
	}
	return t
}

func (t *sourceType) qualified(c, v, r bool, a atomicKind) *sourceType {
	u := *t
	if t.kind == cArray {
		u.element = t.element.qualified(c, v, r, a)
	} else if t.kind != cFunction {
		u.qualifiers = pointerQualifiers(c, v)
		if r {
			u.qualifiers |= restrictPointer
		}
		u.atomic = a
	}
	return &u
}

func (d declaration) functionType(result *sourceType) *sourceType {
	d.ctype = &sourceType{kind: cFunction, element: result, signature: &d}
	return d.ctype
}

func (d *declaration) bindShape() {
	if d.function {
		return
	}
	t := d.sourceType().leaf().array(d.dimensions(), d.extents)
	if d.incomplete {
		if t.kind != cArray {
			t = t.array([]int{0}, nil)
		}
		t.bound = 0
	}
	d.ctype = t
}

func (d declaration) sourceType() *sourceType {
	if d.ctype != nil {
		return d.ctype
	}
	t := &sourceType{enumeration: d.enumeration, source: d.source, atomic: d.atomic, scalar: d.pointedType(), qualifiers: pointerQualifiers(d.readOnly || d.table, d.volatile)}
	if d.tag != "" {
		t.kind, t.record = cRecord, d.recordType()
	}
	return t.array(d.dimensions(), d.extents)
}

func (p *frontend) sourceName(id token) *sourceType {
	if id.Text == "__func__" && p.signature.function && len(p.scopes) > 0 {
		return p.functionName(id).sourceType()
	}
	if owner, k := p.parameter(id.Text); owner != nil {
		t := owner.signature.formalType(k).bodySlot().ctype
		if row := owner.signature.formalType(k).row; row != nil {
			t = t.withShape(row.extents[1 : len(row.extents)-1])
		}
		return t
	}
	d, ok := p.lookup(id)
	if !ok || d.alias {
		return nil
	}
	if d.target != "" {
		return p.decls[d.target].sourceType().pointer()
	}
	return d.sourceType()
}

func (t *sourceType) withShape(e []extent) *sourceType {
	if t == nil || len(e) == 0 {
		return t
	}
	v := *t
	if t.kind == cArray {
		v.runtime = e[0]
		e = e[1:]
	}
	v.element = t.element.withShape(e)
	return &v
}

func (p *frontend) memberType(t *sourceType, name string) *sourceType {
	m, ok := t.record.layout().resolveMember(name)
	if !ok {
		return nil
	}
	return p.completeTags(m.typ).qualifiedArray(t.qualifiers)
}

func (t *sourceType) qualifiedArray(q pointerKind) *sourceType {
	v := *t
	if t.kind == cArray {
		v.element = t.element.qualifiedArray(q)
	} else {
		v.qualifiers = pointerQualifiers(q.constant() || t.qualifiers.constant(), q.volatile() || t.qualifiers.volatile()) | (t.qualifiers|q)&restrictPointer
	}
	return &v
}

func (t *sourceType) accepts(u *sourceType) bool {
	if t == nil || u == nil || t.kind != cPointer || u.kind != cPointer {
		return false
	}
	a, b := *t.element, *u.element
	if !a.qualifiers.accepts(b.qualifiers) {
		return false
	}
	if a.isVoid() || b.isVoid() {
		return a.kind != cFunction && b.kind != cFunction
	}
	a.qualifiers, b.qualifiers = 0, 0
	return a.compatible(&b)
}

func (t *sourceType) containsCallback() bool {
	for ; t != nil; t = t.element {
		if t.kind == cFunction {
			return true
		}
	}
	return false
}

func completeObject(t *sourceType) bool {
	for t != nil && t.kind == cArray {
		if t.bound == 0 && t.runtime.count == "" && t.boundValue == nil {
			return false
		}
		t = t.element
	}
	return t != nil && t.kind != cFunction && !(t.kind == cScalar && t.scalar == Void) &&
		!(t.kind == cRecord && (len(t.record.fields) == 0 || incompleteFields(t.record.fields)))
}

func (t *sourceType) isVoid() bool {
	return t.kind == cScalar && t.scalar == Void
}

// C11 6.5.15p6 combines the immediate target qualifiers independently
// of the choice between compatible targets and a pointer to void.
func conditionalPointerType(a, b *sourceType) *sourceType {
	t, u := unqualifiedValue(a), unqualifiedValue(b)
	if t == nil || u == nil || t.kind != cPointer || u.kind != cPointer {
		return nil
	}
	q := t.element.leaf().qualifiers | u.element.leaf().qualifiers
	if u.element.isVoid() {
		t = u
	} else if !t.element.isVoid() {
		if !compatibleTargets(t, u) {
			return nil
		}
		t = t.composite(u)
	}
	t.element = t.element.qualifiedArray(q)
	return t
}

func compatibleTargets(t, u *sourceType) bool {
	x, y := *t.element, *u.element
	x.qualifiers, y.qualifiers = 0, 0
	return x.compatible(&y)
}
