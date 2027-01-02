package ir

import (
	"fmt"
	"slices"

	"github.com/addrummond/djnz51/internal/parse"
)

// Field order determines the physical layout. Scalar fields have byte
// alignment, including multi-byte integer fields.
type field struct {
	// All flattened occurrences share the element projection. Layout and
	// qualifiers inherited from enclosing aggregates belong to each occurrence.
	slot                               *lvalue
	name, callbackKey                  string
	typ                                Type
	boolean, volatile, union, readOnly bool
	bits                               bitField
	layout                             *recordLayout
	flexible                           bool
	offset                             int
}

func (p *frontend) recordSpec(s *parse.Specifiers) declaration {
	kind := s.Keywords[0]
	union := kind.Text == "union"
	operand := s.Operand()
	tag := operand.Tag
	if tag.Text == "" {
		tag = kind
		tag.Text = fmt.Sprintf("@anonymous.%s%d", p.prefix, len(p.tags))
	} else {
		tag.Text = p.recordTag(tag, true)
	}
	if old, ok := p.tags[tag.Text]; ok && (!incompleteFields(old) || old[0].union != union) || p.enumTags[0][tag.Text] != nil {
		p.fail(tag, "duplicate %s tag %q", kind.Text, tag.Text)
		return declaration{}
	}
	// A tag is visible in its own member list, but its size is unknown.
	p.tags[tag.Text] = []field{{union: union}}
	if p.index != nil {
		p.index.Members[tag.Text] = map[string]token{}
		p.index.Tags[tag.Text] = operand.Tag
	}
	fields := p.memberList(tag, union, operand.Members)
	if p.failed {
		// Forward typedefs can still refer to this incomplete tag during recovery.
		return declaration{}
	}
	p.tags[tag.Text] = fields
	if operand.Tag.Text == "" {
		p.anonymous[tag.Text] = anonymousRecord{p.prefix, fields}
	}
	p.module.records = append(p.module.records, structParam{tag.Text, fields})
	return declaration{tag: tag.Text, fields: fields}
}

func (p *frontend) memberList(tag token, union bool, nodes []*parse.Declaration) (fields []field) {
	var pack bitPack
	layout := &recordLayout{union: union, names: map[string][]int{}}
	add := func(at token, m recordMember) {
		j := len(layout.members)
		layout.members = append(layout.members, m)
		expose := func(name string, tail []int) {
			if layout.names[name] != nil {
				p.fail(at, "duplicate field %q", name)
				return
			}
			layout.names[name] = append([]int{j}, tail...)
			if p.index != nil {
				id := at
				if m.anonymous {
					id = p.index.Members[m.typ.record.tag][name]
				} else {
					p.index.Declarations[id] = p.indexType(m.typ)
				}
				p.index.Members[tag.Text][name] = id
			}
		}
		if m.anonymous {
			for name, path := range m.typ.record.layout().layoutInfo().names {
				expose(name, path)
			}
		} else if !m.padding {
			expose(m.name, nil)
		}
	}
	for _, node := range nodes {
		if p.failed {
			return
		}
		if node.Assertion != nil {
			p.checkAssertion(node)
			continue
		}
		anon := node.Operand().Defined && len(node.Declarators) == 0 && node.Operand().Tag.Text == ""
		if len(fields) > 0 && fields[len(fields)-1].flexible {
			p.fail(node.At, "flexible array member must be last")
			return
		}
		if anon {
			spec := p.resolveSpec(&node.Specifiers)
			if p.failed {
				return
			}
			if spec.tag == "" || spec.hasFlexibleMember() {
				p.fail(node.At, "invalid anonymous aggregate")
				return
			}
			m := recordMember{typ: spec.ctype, first: len(fields), anonymous: true}
			add(node.At, m)
			fields = expandMember(fields, m, field{union: union})
			pack = bitPack{}
			continue
		}
		aligned := p.checkAlignment(node)
		if len(node.Storage)+len(node.Functions) > 0 || len(node.Declarators) == 0 {
			p.fail(node.At, "expected field declaration")
			return
		}
		base := p.resolveSpec(&node.Specifiers)
		for idx, item := range node.Declarators {
			t, id := p.composeType(base, item.Declarator)
			if t.kind == cFunction {
				p.fail(id, "field cannot have function type")
				return
			}
			spec, ops := p.projectDecl(base, t, id, memberDecl)
			if p.failed {
				return
			}
			typ, boolean, volatile := spec.typ, spec.boolean, spec.volatile || spec.atomic != 0
			stored := spec.stored
			if len(spec.effects) > 0 {
				p.fail(id, "variably modified member")
				return
			}
			if spec.hasFlexibleMember() {
				p.fail(id, "aggregate member contains a flexible array")
				return
			}
			if typ == Void && spec.tag == "" {
				p.fail(id, "void field")
				return
			}
			unnamed := id.Text == ""
			if unnamed {
				id = node.At
				id.Text = fmt.Sprintf("@padding%d", len(fields))
			}
			slot := spec.objectSlot()
			f := field{slot: &slot, name: id.Text, typ: typ, boolean: boolean, union: union, readOnly: spec.readOnly, volatile: volatile}
			if spec.callback != nil {
				if item.Width != nil {
					p.fail(id, "invalid callback member")
					return
				}
				f.callbackKey = "field." + tag.Text + "." + id.Text
			}
			if spec.atomic != 0 && item.Width != nil {
				p.fail(id, "unsupported atomic field")
				return
			}
			if len(ops) > 0 && ops[0].missing() {
				if union || len(layout.names) == 0 {
					p.fail(id, "flexible array must follow a named struct member")
					return
				}
				f.flexible = true
				if idx+1 != len(node.Declarators) {
					p.fail(id, "flexible array member must be last")
					return
				}
			}
			m := recordMember{name: id.Text, typ: spec.ctype, first: len(fields), padding: unnamed, flexible: f.flexible}
			if item.Width != nil {
				if union {
					pack = bitPack{}
				}
				if aligned || stored != 0 || spec.tag != "" {
					p.fail(id, "bit-fields require integer struct members without alignment specifiers")
					return
				}
				if f.typ.real() {
					p.fail(id, "bit-field requires an integer type")
					return
				}
				width, _ := p.integerConstant(item.Width)
				if !pack.append(&fields, f, width, unnamed) {
					p.fail(id, "invalid bit-field type or width")
					return
				}
			} else {
				pack = bitPack{}
				if len(ops) > 0 {
					var dims []int
					size := spec.elementSize()
					for j, op := range ops {
						// A flexible member has no allocated outer elements.
						// Its element type and inner strides are still complete.
						if j == 0 && m.flexible {
							dims = append(dims, 0)
							continue
						}
						n := p.fixedBound(op, "array", maxObjectSize)
						if size < 1 || n < 1 || n > maxObjectSize/size || len(dims) >= 64 {
							p.fail(id, "array member exceeds size or dimension limit")
							return
						}
						size *= n
						dims = append(dims, n)
					}
					m.typ = spec.ctype.array(dims, nil)
				}
				fields = expandMember(fields, m, f)
			}
			if len(fields) > m.first {
				add(id, m)
			}
			if p.failed {
				return
			}
		}
	}
	if p.failed {
		return
	}
	if len(fields) == 0 {
		p.fail(tag, "empty struct")
		return
	}
	p.layoutRecord(tag, layout, fields)
	return
}

func (d declaration) hasFlexibleMember() bool {
	return len(d.fields) > 0 && d.fields[len(d.fields)-1].flexible
}

func (d declaration) union() bool { return len(d.fields) > 0 && d.fields[0].union }

func (d declaration) objectSize() int {
	return max(1, d.length) * d.elementSize()
}

func (d declaration) elementSize() int {
	if l := d.layoutInfo(); l != nil {
		return l.size
	}
	if d.tag == "" {
		return scalarSize(d.typ)
	}
	size := 0
	for _, f := range d.fields {
		if f.union {
			size = max(size, f.storageType().Width())
		} else {
			size += f.storageType().Width()
		}
	}
	return size
}

// The address of a scalarized record is the address of its first
// field. Block records and arrays with multiple records use one allocation.
func (d declaration) storageBase() string {
	if d.tag != "" && d.length <= 1 && !d.blockRecord() && !incompleteFields(d.fields) {
		return d.name + "." + d.fields[0].name
	}
	return d.name
}

func (p *lowerer) defineObject(d declaration) {
	vars, objects := &p.program.Globals, &p.program.Objects
	automatic := p.fn != nil && !d.static
	if d.atomic != 0 {
		d.volatile = true
	}
	if !automatic && d.codeEligible() {
		p.program.markConstant(d)
	}
	if automatic {
		vars, objects = &p.fn.Locals, &p.fn.Objects
	}
	add := func(name string, typ Type, volatile, boolean bool) {
		*vars = append(*vars, Global{name, typ, volatile})
		if boolean && !automatic {
			p.program.Bools[name] = true
		}
	}
	if d.tag != "" && (d.length > 1 || d.blockRecord()) {
		// The whole array is placed as one allocation. Each indexed
		// instruction carries the scalar type of the selected member.
		obj := Object{Name: d.name, Members: []string{d.name}, Size: d.objectSize(), Array: true}
		volatile := d.volatile
		if d.blockRecord() {
			obj.RecordTypes = []Type{Byte}
		}
		for _, f := range d.fields {
			volatile = volatile || f.volatile
			if t := f.accessType(); t != Void && !slices.Contains(obj.RecordTypes, t) {
				obj.RecordTypes = append(obj.RecordTypes, t)
			}
		}
		add(d.name, Byte, volatile, false)
		*objects = append(*objects, obj)
		return
	}
	if d.tag != "" {
		obj := Object{Name: d.name, Size: d.objectSize(), Union: d.union()}
		for _, f := range d.fields {
			if f.storageType() == Void {
				continue
			}
			name := d.name + "." + f.name
			add(name, f.storageType(), d.volatile || f.volatile, f.boolean && f.bits.width == 0)
			obj.Members = append(obj.Members, name)
		}
		*objects = append(*objects, obj)
		return
	}
	if d.ctype != nil && d.ctype.kind == cScalar && d.length == 0 && d.stored == 0 && d.callback == nil {
		p.program.rememberType(d.name, 0, typedObject{typ: accessType{scalar: d.typ}})
	}
	add(d.name, d.typ, d.volatile, d.boolean && d.length == 0)
	if d.length != 0 {
		*objects = append(*objects, Object{Name: d.name, Members: []string{d.name}, Size: d.objectSize(), Array: true})
	}
}

func scalarSize(t Type) int {
	return t.Width()
}

// A file-local pointer is an alias only when all uses are direct accesses.
// It has no runtime representation. Unsupported uses are rejected by place.
func (p *frontend) pointer(d declaration, id token) declaration {
	if !d.static || d.function || d.table || d.length != 0 {
		p.fail(d.pos, "expected a file-static pointer initialized with &object")
		return declaration{}
	}
	target := p.object(id)
	if target.threadLocal {
		p.fail(id, "thread-local address in static initializer")
		return declaration{}
	}
	if target.target != "" || target.length != 0 || target.table || !d.compatible(target) {
		p.fail(id, "incompatible pointer target %q", id.Text)
		return declaration{}
	}
	d.target = id.Text
	d.defined = true
	return d
}

// An lvalue carries a computed index so a read-modify-write evaluates a
// volatile subscript exactly once.
type lvalue struct {
	ctype        *sourceType
	row          *declaration
	callback     *declaration
	callbackKey  string
	atomicTarget atomicKind
	atomic       atomicKind
	source       sourceKind
	layers       pointerLayers
	constSlot    bool
	volatileSlot bool
	indirectSlot bool // An indirect load or store of a pointer, as in *pp = p.
	record       structParam
	pointee      Type
	name         string
	typ          Type
	boolean      bool
	index        int // -1 for scalar
	stored       pointerKind
	bits         bitField
	snapshot     *bitSnapshot
}

func (p *lowerer) load(l lvalue, id token) int {
	if l.atomic != 0 {
		return p.atomicScalar(l, id, "load", OpInvalid, -1, -1, seqOrder, false)
	}
	return p.rawLoad(l, id)
}

func (p *lowerer) rawLoad(l lvalue, id token) int {
	if l.bits.width != 0 {
		return p.loadBits(l, id)
	}
	i := Inst{Op: OpLoad, Volatile: l.volatileSlot && l.index >= 0, Name: l.name, Line: id.Line}
	if l.name == "" {
		i.Op = OpIndLoad
		i.access = &typedAccess{at: id, typ: accessType{scalar: l.typ, pointer: l.indirectSlot}}
		i.X = l.index
	} else if l.index >= 0 {
		i.Op = OpALoad
		i.X = l.index
	}
	x := p.value(l.typ, i)
	return x
}

// Conversion to _Bool tests the entire expression before narrowing to a
// byte. The result of a comparison already has the required range.
func (p *lowerer) boolean(x int, id token) int {
	if x < 0 {
		p.invalidPlan(id, "void expression used as a value")
		return -1
	}
	last := p.fn.Code[p.pc()-1]
	if last.Dst != x {
		last = Inst{}
	}
	switch last.Op {
	case OpAsmOut:
		// JBC results and carry/bit outputs are already zero or one.
		if prev := p.fn.Code[p.pc()-2]; prev.Op == OpAsm {
			if prev.Name != "" || prev.Atomic != nil && prev.Atomic.Phase == "enter" {
				return x
			}
			for _, binding := range prev.Assembly().Bindings {
				if binding.Output == 0 && (binding.Kind == "c" || binding.Kind == "bit") {
					return x
				}
			}
		}
	case OpCall:
		// A boolean self-call already returns 0 or 1. Keep the result
		// adjacent to its return so tail recursion stays visible.
		if p.boolReturn && last.Name == p.fn.Name && last.Dst == x {
			return x
		}
	case OpEq, OpNe, OpGt, OpGe, OpLt, OpLe:
		return x
	case OpConst:
		if last.Value <= 1 && !p.fn.Temps[x].real() {
			return x
		}
	}
	zero := p.value(Int, Inst{Op: OpConst, Line: id.Line})
	return p.binary(OpNe, id, x, zero)
}

func (p *lowerer) store(l lvalue, x int, id token) int {
	if l.atomic != 0 {
		return p.atomicScalar(l, id, "store", OpInvalid, x, -1, seqOrder, false)
	}
	return p.rawStore(l, x, id)
}

func (p *lowerer) rawStore(l lvalue, x int, id token) int {
	if l.boolean {
		x = p.boolean(x, id)
	}
	if l.bits.width != 0 {
		return p.storeBits(l, x, id)
	}
	x = p.convert(x, l.typ, id)
	i := Inst{Op: OpStore, Volatile: l.volatileSlot && l.index >= 0, Name: l.name, X: x, Line: id.Line}
	if l.name == "" {
		i.Op = OpIndStore
		i.access = &typedAccess{at: id, typ: accessType{scalar: l.typ, pointer: l.indirectSlot}}
		i.Y = l.index
		i.Dst = -1
	} else if l.index >= 0 {
		i.Op = OpAStore
		i.Y = l.index
	}
	p.emit(i)
	return x
}

func (p *frontend) object(id token) declaration {
	d, ok := p.lookup(id)
	if d.alias || d.enumerator {
		p.fail(id, "%q is not an object", id.Text)
		return declaration{}
	}
	if !ok {
		p.fail(id, "undeclared object %q", id.Text)
		return declaration{}
	}
	if d.function {
		p.fail(id, "%q is a function", id.Text)
		return declaration{}
	}
	return d
}
