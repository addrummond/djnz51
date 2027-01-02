package ir

import "github.com/addrummond/djnz51/internal/parse"

type declContext = parse.Context

const (
	namedDecl = parse.Named

	abstractDecl = parse.Abstract
	memberDecl   = parse.Member
)

// A constructor exists only while checking a declarator. A saved type is
// already resolved and may supply further array or pointer layers.
type constructor struct {
	kind       cKind
	saved      *sourceType
	element    *constructor
	op         *parse.Operator
	qualifiers pointerKind
	atomic     atomicKind
}

func resolved(t *sourceType) *constructor {
	return &constructor{kind: t.kind, saved: t, qualifiers: t.qualifiers}
}

func (t *constructor) child() *constructor {
	if t.saved != nil {
		return resolved(t.saved.element)
	}
	return t.element
}

func (t *constructor) pointer() *constructor { return &constructor{kind: cPointer, element: t} }

func (p *frontend) composeType(d declaration, decl *parse.Declarator) (*constructor, token) {
	return p.deriveType(d.sourceType(), decl), decl.Name
}

// A dimension comes from a declarator or an already captured typedef.
// A saved VLA count is read directly, without rebinding its expression.
type dimension struct {
	at    token
	op    *parse.Operator
	saved *sourceType
}

func (o dimension) function() bool { return o.op != nil && o.op.Kind == parse.FunctionOp }

func (o dimension) missing() bool {
	if o.saved != nil {
		return o.saved.bound == 0 && o.saved.runtime.count == ""
	}
	return o.op == nil || o.op.Bound == nil
}

func (p *frontend) resolveBound(o dimension) arrayBound {
	if o.saved == nil {
		return p.checkBound(o.op.Bound, o.op.Bound.At)
	}
	t := o.saved
	b := arrayBound{at: o.at, fixed: t.bound, value: t.boundValue}
	if t.runtime.count != "" {
		b.fixed = 0
		b.value = &checkedExpr{kind: exName, at: o.at, typ: Uint, place: &lvalue{name: t.runtime.count, typ: Uint, index: -1}}
	}
	return b
}

func (p *frontend) deriveType(base *sourceType, decl *parse.Declarator) *constructor {
	root := resolved(base)
	// A declarator describes how to use the name to get the base type.
	// Invert those operations to build the type of the name. For (*p)[3]
	// the use is dereference then index, so wrap int in array then pointer.
	for i := len(decl.Ops) - 1; i >= 0; i-- {
		op := &decl.Ops[i]
		switch op.Kind {
		case parse.PointerOp:
			q, atomic := pointerSpec(*op)
			root = &constructor{kind: cPointer, element: root, qualifiers: q, atomic: atomic}
		case parse.ArrayOp:
			if root.kind == cFunction {
				p.fail(op.At, "invalid array or function declarator")
			}
			root = &constructor{kind: cArray, element: root, op: op}
		case parse.FunctionOp:
			if root.kind == cArray || root.kind == cFunction {
				p.fail(op.At, "invalid array or function declarator")
			}
			root = &constructor{kind: cFunction, element: root, op: op}
		}
	}
	return root
}

// Strip consecutive array nodes together for the fixed and runtime
// shape builders. The resulting operators run from outer to inner dimension.
func arrayBounds(t *constructor) (*constructor, []dimension) {
	var bounds []dimension
	for t.kind == cArray {
		o := dimension{saved: t.saved}
		if t.op != nil {
			o = dimension{at: t.op.At, op: t.op}
		}
		bounds = append(bounds, o)
		t = t.child()
	}
	return t, bounds
}

// Project source types onto storage and calling convention metadata.
func (p *frontend) projectDecl(base declaration, t *constructor, id token, ctx declContext) (declaration, []dimension) {
	base.ctype = base.sourceType().leaf()
	base.length, base.dims = 0, nil
	base.extents = nil
	var suffix []dimension
	if t.kind == cFunction && t.op != nil {
		if ctx != namedDecl {
			p.fail(id, "expected object type")
			return declaration{}, nil
		}
		suffix = []dimension{{at: t.op.At, op: t.op}}
		t = t.child()
	} else if t.kind == cArray {
		t, suffix = arrayBounds(t)
		for _, dim := range suffix {
			if dim.op != nil && dim.op.Star {
				p.fail(dim.at, "[*] requires prototype scope")
				return declaration{}, nil
			}
		}
	}

	d := p.projectType(base, t, id)
	if incompleteFields(d.fields) && ctx != namedDecl {
		p.fail(id, "incomplete aggregate type")
	}
	return d, suffix
}

// Resolve fresh constructors inside out. A typedef subtree is immutable,
// including its captured VLA counts and already adjusted parameter list.
func (p *frontend) resolveConstructors(t *constructor) *sourceType {
	if p.failed || t == nil {
		return nil
	}
	if t.saved != nil {
		return t.saved
	}
	if p.depth >= 512 {
		p.fail(token{}, "nesting too deep")
		return nil
	}
	p.depth++
	defer func() { p.depth-- }()
	// Bounds introduce names from left to right, even though the type
	// itself is assembled from the element outward.
	v := sourceType{kind: t.kind, qualifiers: t.qualifiers, atomic: t.atomic}
	if t.kind == cArray {
		v.star = t.op.Star
		if t.op.Star && !p.prototype {
			p.fail(t.op.At, "[*] requires prototype scope")
			return nil
		}
		if t.op.Bound != nil {
			b := p.checkBound(t.op.Bound, t.op.Bound.At)
			v.bound, v.boundValue = b.fixed, b.value
		}
	}
	v.element = p.resolveConstructors(t.element)
	if p.failed {
		return nil
	}
	if t.kind == cFunction {
		result := p.typeDeclaration(v.element, t.op.At)
		if p.failed {
			return nil
		}
		sig := p.callbackSignature(result, t.op)
		if p.failed {
			return nil
		}
		return sig.callback.ctype
	}
	return &v
}

func (p *frontend) projectType(base declaration, t *constructor, id token) declaration {
	if t.saved == base.ctype {
		return base
	}
	typ := p.resolveConstructors(t)
	if p.failed {
		return declaration{}
	}
	d := p.typeDeclaration(typ, id)
	d.vaList = base.vaList
	if len(d.effects) > 0 && p.actionPlan != nil {
		p.planEffects(d.effects)
		d.effects = nil
	}
	return d
}

// Adjust only the outer array or function. Preserve the original first
// bound for entry effects, even though it contributes no pointer stride.
func (p *frontend) parameterType(fn *declaration, k int, base declaration, t *constructor, id token) declaration {
	base.ctype = base.sourceType().leaf()
	base.length, base.dims, base.extents = 0, nil, nil
	if t.kind == cFunction {
		t = t.pointer()
	}
	var outer dimension
	adjusted := t.kind == cArray
	if adjusted {
		_, dims := arrayBounds(t)
		outer = dims[0]
		t = t.child().pointer()

		if outer.op != nil {
			t.qualifiers, _ = pointerSpec(*outer.op)
		}
	} else {
		outer.at = id
	}
	var pointers []*constructor
	elem := t
	for elem.kind == cPointer {
		pointers = append(pointers, elem)
		elem = elem.child()
	}
	if elem.kind != cArray {
		if adjusted {
			p.arrayParameter(fn, k, []dimension{outer})
		}
		return p.projectType(base, t, id)
	}
	leaf, dims := arrayBounds(elem)
	p.arrayParameter(fn, k, append([]dimension{outer}, dims...))
	if p.failed {
		return declaration{}
	}
	a := fn.arrays[k]
	for inner := leaf; inner != nil && inner.kind != cFunction; inner = inner.element {
		if inner.op != nil && inner.op.Star {
			a.star = true
		}
	}
	d := p.projectType(base, leaf, id)
	if p.failed {
		return declaration{}
	}
	if d.stored != 0 {
		row := d
		row.dims = a.fixed
		a.nested = &row
		d.effects = nil
		fn.arrays[k] = a
	}
	if d.typ == Void && d.tag == "" || incompleteFields(d.fields) {
		p.fail(id, "expected integer matrix parameter")
		return declaration{}
	}
	typ := d.ctype.array(a.fixed[1:], nil)
	d = p.rowPointer(d, nil)
	for j := len(pointers) - 1; j >= 0; j-- {
		q := pointers[j].qualifiers
		typ = typ.pointer()
		typ.qualifiers = q
		if j > 0 {
			d.layers = d.layers.add(q.constant(), q.volatile())
		}
	}
	d.ctype = typ
	d.readOnly, d.volatile = typ.qualifiers.constant(), typ.qualifiers.volatile()
	return d
}
