package ir

import (
	"maps"
	"strings"

	"github.com/addrummond/djnz51/internal/parse"
)

var expressionOps = map[string]Operation{
	"=": OpStore, "+=": OpAdd, "-=": OpSub, "*=": OpMul, "/=": OpDiv, "%=": OpMod,
	"<<=": OpShl, ">>=": OpShr, "&=": OpAnd, "|=": OpOr, "^=": OpXor,
	"|": OpOr, "^": OpXor, "&": OpAnd,
	"==": OpEq, "!=": OpNe, "<": OpLt, ">": OpGt, "<=": OpLe, ">=": OpGe,
	"<<": OpShl, ">>": OpShr, "+": OpAdd, "-": OpSub, "*": OpMul, "/": OpDiv, "%": OpMod,
}

type exprKind uint8

const (
	exInvalid exprKind = iota
	exName
	exLiteral
	exUnary
	exAddress
	exIndirect
	exUpdate
	exPostUpdate
	exBinary
	exAssign
	exSelect
	exComma
	exIndex
	exMember
	exCall
	exCast
	exString
	exSize
	exCompound
	exVAArg
	exSubrow
	exCheckedInteger
	exNop
	exHalt
	exIRQSave
	exIRQRestore
	exParity
	exTestAndClear
	exAssert
	exFunction
	exAtomic
	exRecordArgument
	exDiscardRecord
	exRecordAddress
)

type rowAction uint8

const (
	selectRow rowAction = iota
	dereferenceRow
	addressRow
)

// Classify the operation once. The token stays intact for diagnostics.
func checkedOperation(s *parse.Expr) *checkedExpr {
	x := &checkedExpr{at: s.At}
	switch s.Kind {
	case parse.ExprName:
		x.kind = exName
	case parse.ExprLiteral:
		x.kind = exLiteral
	case parse.ExprPrefix, parse.ExprPostfix:
		switch s.At.Text {
		case "&":
			x.kind = exAddress
		case "*":
			x.kind = exIndirect
		case "++", "--":
			x.kind = exUpdate
			if s.Kind == parse.ExprPostfix {
				x.kind = exPostUpdate
			}
			x.op = OpAdd
			if s.At.Text == "--" {
				x.op = OpSub
			}
		default:
			x.kind = exUnary
			switch s.At.Text {
			case "+":
				x.op = OpAdd
			case "-":
				x.op = OpSub
			case "~":
				x.op = OpXor
			case "!":
				x.op = OpEq
			}
		}
	case parse.ExprBinary:
		x.kind = exBinary
	case parse.ExprAssign:
		x.kind = exAssign
	case parse.ExprSelect:
		x.kind = exSelect
	case parse.ExprComma:
		x.kind = exComma
	case parse.ExprIndex:
		x.kind = exIndex
	case parse.ExprMember:
		x.kind = exMember
	case parse.ExprCall:
		x.kind = exCall
	case parse.ExprCast:
		x.kind = exCast
	case parse.ExprString:
		x.kind = exString
	case parse.ExprSize:
		x.kind = exSize
	case parse.ExprCompound:
		x.kind = exCompound
	case parse.ExprVAArg:
		x.kind = exVAArg
	}
	switch x.kind {
	case exBinary, exAssign:
		x.op = expressionOps[s.At.Text]
		switch s.At.Text {
		case "&&":
			x.logic = andThen
		case "||":
			x.logic = orElse
		}
	}
	return x
}

type shortCircuit uint8

const (
	andThen shortCircuit = iota + 1
	orElse
)

// A checked expression describes the source value, including whether it
// designates storage. A pointer can use a compact base plus an offset even
// though its C type and stride are independent of that representation.
type checkedExpr struct {
	constexpr          bool
	ctype              *sourceType
	flow               string
	register           bool
	valueOnly          bool // &* retains the operand location for loading only
	effects            []typeEffect
	atomic             *checkedAtomic
	recordArg          *checkedRecordPointer
	record             *checkedRecord
	stringArg          []byte
	kind               exprKind
	op                 Operation
	logic              shortCircuit
	funcName           bool
	rowAction          rowAction
	cb                 *callbackRef
	member             *memberAddress
	literal            *checkedLocal
	at                 token
	left, right, third *checkedExpr
	args               []*checkedExpr
	typ                Type
	arithmetic         arithmeticTypes
	place              *lvalue
	cursor             *checkedExpr
	pointer            *lvalue
	base               string
	modifiable         bool
	bits               uint64
	call               *declaration
	boolean            bool
	array              *declaration
	table              bool
	size               extent
}

func (x *checkedExpr) byteConstant() bool {
	return (x.kind == exLiteral || x.constexpr) && !x.typ.real() && x.bits <= 255 && (!x.typ.Signed() || signedValue(x.bits, x.typ) >= 0)
}

func (x *checkedExpr) isUpdate() bool { return x.kind == exUpdate || x.kind == exPostUpdate }

func (x *checkedExpr) scalar() bool {
	return x != nil && x.pointer == nil && x.cb == nil && x.typ != Void
}

func (x *checkedExpr) addressable() bool {
	return !x.valueOnly && x.hasLocation()
}

func (x *checkedExpr) hasLocation() bool {
	return x.place != nil || x.kind == exIndex || x.kind == exIndirect
}

// Resolve names before emitting any instructions. The symbol environment is
// shared with declaration checking, but only lowering can allocate temporaries.
func (p *frontend) checkName(id token) *checkedExpr {
	if id.Text == "__func__" && !p.signature.function {
		return nil
	}
	x := &checkedExpr{kind: exName, at: id}
	var slot lvalue
	if owner, k := p.parameter(id.Text); owner != nil {
		d := owner.signature
		paramType := d.formalType(k)
		if paramType.record.tag != "" && paramType.stored == 0 {
			return nil
		}
		slot = owner.paramSlot(k)
		x.register = paramType.register
		if paramType.stored != 0 {
			if paramType.record.tag != "" && !owner.fullParam(k) {
				// A specialized record parameter has a base but no offset slot.
				// Direct member access and forwarding can still use that base.
				x.recordArg = &checkedRecordPointer{parameter: k}
			} else if !owner.fullParam(k) {
				x.base = formal(d.name, k)
			}
		}
		slot.constSlot = paramType.constSlot
	} else {
		var d declaration
		var ok bool
		if id.Text == "__func__" {
			x.funcName = true
			x.stringArg = append([]byte(p.signature.pos.Text), 0)
			d, ok = p.functionName(id), true
		} else {
			d, ok = p.lookup(id)
		}
		if ok && d.tag != "" && d.stored == 0 && d.length > 0 && !d.alias && !d.function {
			if d.register {
				return nil
			}
			x = p.arrayValue(d, id)
			if x.pointer.row == nil {
				x.recordArg = &checkedRecordPointer{parameter: -1, target: &checkedRecord{object: d, at: id}}
			}
			return x
		}
		if ok && d.function && !d.alias {
			x.kind = exFunction
			x.typ = Uint
			x.ctype = d.ctype
			x.cb = &callbackRef{sig: &d, target: &d}
			return x
		}
		if ok && d.target != "" {
			// A fixed alias denotes the address of its file-scope target,
			// even when a local declaration shadows the target's name.
			obj := p.decls[d.target]
			if obj.tag != "" {
				return p.recordAddress(&checkedRecord{at: id, object: obj, category: namedRecord})
			}
			target := p.namedObject(obj, id)
			return p.locationAddress(target, id)
		}
		if !ok || d.function || d.alias || d.tag != "" {
			return nil
		}
		if d.enumerator {
			x.kind, x.typ, x.bits = exLiteral, d.typ, d.value
			return x
		}
		if d.length != 0 || d.table || d.incomplete {
			if len(d.dimensions()) == 0 && !(d.incomplete || d.table) {
				return nil
			}
			addr := p.arrayValue(d, id)
			addr.funcName, addr.stringArg = x.funcName, x.stringArg
			x = addr
			if x.pointer.row != nil || d.stored != 0 {
				return x
			}
			x.base = d.name
			if d.objectSize() >= 256 || d.incomplete {
				if p.module != nil {
					if p.module.wide == nil {
						p.module.wide = map[string]bool{}
					}
					p.module.wide[d.name] = true
				}
				x.base = ""
			}
			return x
		}
		return p.namedObject(d, id)
	}
	return p.checkedSlot(x, slot)
}

func (p *frontend) checkOperation(s *parse.Expr, depth int) *checkedExpr {
	if s == nil || depth >= 512 || p.failed {
		return nil
	}
	t := s.At
	x := checkedOperation(s)
	child := func(s *parse.Expr) *checkedExpr { return p.checkExpression(s, depth+1) }
	switch s.Kind {
	case parse.ExprString:
		text := p.decodeString(s)
		d := text.declaration()
		if d.objectSize() > maxCodeObject {
			p.fail(t, "string too long for table")
			return nil
		}
		x = p.arrayValue(d, t)
		x.kind, x.stringArg = exString, text.bytes()
		return x
	case parse.ExprCompound:
		plan := p.compoundPlan(s)
		if plan == nil {
			return nil
		}
		d := plan.object
		if d.length > 0 {
			x = p.arrayValue(d, t)
			x.kind, x.literal = exCompound, plan
			return x
		}
		if d.tag != "" {
			return nil
		}
		// A scalar literal designates the same kind of slot as a
		// declared object. Lowering supplies its storage name.
		slot, _ := initSlot(d, 0)
		slot.name = ""
		slot.atomic = d.atomic
		x.ctype = d.sourceType()
		slot.constSlot, slot.volatileSlot = d.readOnly, d.volatile
		x.literal, x.flow = plan, d.name
		return p.checkedSlot(x, slot)
	case parse.ExprPrefix:
		if t.Text == "&" {
			return p.checkAddress(s.Left, t, depth+1)
		}
	case parse.ExprVAArg:
		x.cursor = p.checkCursor(s.Left, true)
		if x.cursor == nil {
			return nil
		}
		typ := p.namedType(s.TypeName)
		if typ == nil {
			return nil
		}
		if typ.kind == cPointer && typ.element.kind == cFunction {
			d := p.typeDeclaration(typ, t)
			x.ctype, x.typ = typ, Uint
			x.cb = &callbackRef{sig: d.callback, cast: true}
			x.flow = variadicSelectors
			return x
		}
		if typ.kind == cPointer {
			d := p.typeDeclaration(typ, t)
			l := d.pointerSlot()
			x.ctype, x.typ, x.pointer, x.effects = d.ctype, p.pointerType(), &l, d.effects
			return x
		}
		if typ.kind == cRecord {
			return nil
		}
		if typ.kind != cScalar || typ.scalar == Void || typ.scalar.IsByte() || typ.scalar == Float || typ.scalar == Float24 || typ.qualifiers.volatile() {
			p.fail(t, "va_arg requires a promoted arithmetic, pointer or aggregate type")
			return nil
		}
		x.ctype = typ
		x.typ = typ.scalar
		return x
	case parse.ExprGeneric:
		if a := p.selectAssociation(s, depth+1); a != nil {
			if a.checked != nil {
				return a.checked
			}
			defer p.enterSelection(a)()
			return child(a.Value)
		}
		return nil
	case parse.ExprSize:
		// C11 6.9p5 excludes references in constant sizeof and
		// _Alignof operands. A variable-length array can make sizeof
		// a runtime expression, so decide after checking the operand.
		if p.functionUses == nil || s.At.Text == "__djnz51_offsetof" {
			return p.checkSize(s, depth+1)
		}
		outer := p.functionUses
		p.functionUses = map[string]bool{}
		size := p.checkSize(s, depth+1)
		if size != nil && size.kind == exSize {
			maps.Copy(outer, p.functionUses)
		}
		p.functionUses = outer
		return size
	case parse.ExprName:
		return p.checkName(t)
	case parse.ExprLiteral:
		switch t.Text {
		case "true":
			x.bits, x.typ = 1, Byte
		case "false":
			x.typ = Byte
		default:
			if t.IsCharacter() {
				x.bits, x.typ = p.character(t)
			} else {
				x.bits, x.typ = integer(t)
				if x.typ == Void && isFloatLiteral(t.Text) {
					x.bits, x.typ = p.realLiteral(t)
				}
			}
		}
		if x.typ == Void && !p.failed {
			p.fail(t, "unsupported integer literal %q", t.Text)
		}
		if p.failed || x.typ == Void {
			return nil
		}
		return x
	case parse.ExprCall:
		return p.checkCall(s, depth, false)
	case parse.ExprMember:
		return p.checkMember(s, depth)
	}
	// A cast's type name can introduce tags and enumerators used by its operand.
	if s.Kind == parse.ExprCast {
		x.ctype = p.namedType(s.TypeName)
		if x.ctype == nil {
			return nil
		}
	}
	var a *checkedExpr
	if s.Kind == parse.ExprComma {
		a = p.discardable(s.Left, depth+1)
	} else {
		a = child(s.Left)
		if a == nil && s.Kind == parse.ExprCast {
			a = p.discardRecord(s.Left, depth+1)
		}
	}
	if s.Kind == parse.ExprAssign || x.isUpdate() {
		if s.Left.Kind == parse.ExprName && (a == nil || !a.modifiable) {
			id := s.Left.At
			if d, ok := p.lookup(id); ok && d.target != "" {
				if x.isUpdate() {
					p.fail(id, "pointer increment on fixed alias")
				} else {
					p.fail(id, "pointer reassignment on fixed alias")
				}
				return nil
			} else if !ok && a == nil {
				p.fail(id, "undeclared object %q", id.Text)
			}
		}
		if a != nil && (!a.addressable() || !a.modifiable || a.cb != nil && x.op != OpStore) {
			p.invalidUpdate(a)
			return nil
		}
	}
	if a == nil {
		return nil
	}
	x.left = a
	if s.Kind == parse.ExprCast {
		return p.checkCast(s, x)
	}
	if a.cb != nil {
		switch t.Text {
		case "*":
			if s.Kind != parse.ExprPrefix {
				return nil
			}
			a.modifiable = false
			a.ctype = a.cb.sig.ctype
			return a
		case "=", "==", "!=":
			x.right = p.checkCallback(s.Right, a.cb.sig, depth+1)
			if x.right == nil {
				p.fail(t, "incompatible callback assignment")
				return nil
			}
			x.typ = Int
			if t.Text == "=" {
				x.cb = &callbackRef{sig: a.cb.sig}
				x.flow = a.flow
				x.typ = Uint
				x.ctype = unqualifiedValue(a.ctype)
			}
			return x
		case "!", "&&", "||", "?", ",":
		default:
			return nil
		}
	}
	switch s.Kind {
	case parse.ExprPrefix, parse.ExprPostfix:
		switch t.Text {
		case "++", "--":
			if a.pointer != nil && !a.hasStride() {
				return nil
			}
			x.typ, x.pointer, x.base = a.typ, a.pointer, a.base
		case "*":
			// *& recovers the location and its single evaluation plan.
			if a.kind == exAddress {
				return a.left
			}
			if !x.indirection(a) {
				if a.kind == exMember && a.pointer == nil {
					p.fail(t, "expected pointer field")
				}
				return nil
			}
		case "!":
			if a.typ == Void {
				return nil
			}
			x.typ = Int
		case "+", "-", "~":
			if !a.scalar() || t.Text == "~" && a.typ.real() {
				return nil
			}
			x.typ = max(Int, a.typ)
		default:
			return nil
		}
		return x
	}
	if s.Kind == parse.ExprSelect {
		x.third = child(s.Middle)
		if x.third == nil {
			return nil
		}
	}
	b := child(s.Right)
	if b == nil {
		return nil
	}
	if s.Kind == parse.ExprAssign && t.Text == "=" {
		dst := lvalue{boolean: a.ctype.scalar == boolPointee}
		if a.pointer != nil {
			dst = *a.pointer
			dst.ctype = a.ctype
		}
		x.right = p.assignmentValue(b, dst, "assignment")
		if x.right == nil {
			return nil
		}
		x.typ, x.pointer = a.typ, a.pointer
		return x
	}
	x.right = b
	if b.cb != nil && p.nullPointerConstant(a) && (t.Text == "==" || t.Text == "!=") {
		a.convertNullCallback(b.cb.sig)
		x.typ = Int
		return x
	}
	if b.cb != nil && s.Kind != parse.ExprComma && s.Kind != parse.ExprSelect && t.Text != "&&" && t.Text != "||" {
		return nil
	}
	switch s.Kind {
	case parse.ExprIndex:
		a, b = pointerOperands(a, b)
		x.left, x.right = a, b
		if !b.scalar() || b.typ.real() || !a.hasStride() || !x.indirection(a) {
			return nil
		}
	case parse.ExprComma:
		x.ctype, x.flow = unqualifiedValue(b.ctype), b.flow
		if b.cb != nil {
			x.cb = &callbackRef{sig: b.cb.sig, cast: true}
		}
		x.typ, x.pointer, x.base, x.table = b.typ, b.pointer, b.base, b.table
	case parse.ExprSelect:
		y := x.third
		if a.typ == Void {
			return nil
		}
		if y.cb != nil || b.cb != nil {
			if p.nullPointerConstant(y) {
				y.convertNullCallback(b.cb.sig)
			}
			if p.nullPointerConstant(b) {
				b.convertNullCallback(y.cb.sig)
			}
			if y.cb == nil || b.cb == nil || !sameCallback(y.cb.sig, b.cb.sig) {
				return nil
			}
			x.typ = Uint
			x.cb = &callbackRef{sig: y.cb.sig, cast: true}
			x.ctype = y.cb.sig.ctype.pointer()
			return x
		}
		if y.scalar() && b.scalar() {
			x.typ = max(Int, y.typ, b.typ)
		} else if y.typ == Void && b.typ == Void {
			x.typ = Void
		} else if !p.conditionalPointer(x, y, b) {
			return nil
		}
	case parse.ExprAssign:
		if !b.scalar() {
			return nil
		}
		if a.pointer != nil {
			if (t.Text != "+=" && t.Text != "-=") || b.typ.real() || !a.hasStride() {
				return nil
			}
			x.pointer, x.base = a.pointer, a.base
		} else if (a.typ.real() || b.typ.real()) && !realOperator(x.op) && t.Text != "=" {
			return nil
		}
		x.typ = a.typ
	case parse.ExprBinary:
		if a.typ == Void || b.typ == Void {
			return nil
		}
		if t.Text == "&&" || t.Text == "||" {
			x.typ = Int
			return x
		}
		// Equality permits conversion between void * and any object
		// pointer. Ordering and subtraction require compatible targets.
		if t.Text == "==" || t.Text == "!=" {
			p.convertNullOperand(a, b)
			if compatiblePointers(a, b) ||
				a.pointer != nil && b.pointer != nil && (a.pointer.voidPointer() || b.pointer.voidPointer()) {
				x.typ = Int
				return x
			}
		}
		if a.pointer != nil && b.pointer != nil && compatiblePointers(a, b) && !a.pointer.voidPointer() {
			switch t.Text {
			case "<", "<=", ">", ">=", "-":
				x.typ = Int
				if t.Text == "-" {
					if !a.hasStride() || !b.hasStride() {
						return nil
					}
					x.typ = Int24
				}
				return x
			}
		}
		if a.pointer != nil || b.pointer != nil {
			if t.Text == "+" {
				if a.pointer != nil && b.pointer != nil {
					p.fail(t, "expected pointer comparison or difference")
					return nil
				}
				a, b = pointerOperands(a, b)
				x.left, x.right = a, b
			}
			if a.pointer == nil || !b.scalar() || b.typ.real() || !a.hasStride() || (t.Text != "+" && t.Text != "-") {
				return nil
			}
			x.typ, x.pointer, x.base, x.table = p.pointerType(), a.pointer, a.base, a.table
			return x
		}
		x.arithmetic = usualArithmetic(x.op, a.typ, b.typ)
		if x.arithmetic.result == Void {
			return nil
		}
		x.typ = x.arithmetic.result
	default:
		return nil
	}
	return x
}

// Arithmetic needs a complete target. Dereferencing a pointer to an
// unknown-bound array is valid because it needs no row displacement.
func (x *checkedExpr) hasStride() bool {
	if x == nil || x.pointer == nil || x.ctype == nil {
		return false
	}
	t := x.ctype.decay()
	return t.kind == cPointer && completeObject(t.element)
}

func (x *checkedExpr) indirection(a *checkedExpr) bool {
	if a.pointer != nil && a.pointer.layers != "" {
		l := *a.pointer
		q := l.layers.outer()
		l.layers = l.layers.inner()
		l.constSlot, l.volatileSlot = q.constant(), q.volatile()
		l.name, l.indirectSlot, l.typ = "", true, a.typ
		if a.ctype != nil {
			l.ctype = a.ctype.decay().element
			l.atomic = l.ctype.atomic
		}
		x.typ, x.modifiable, x.pointer = a.typ, !l.constSlot, &l
		return true
	}
	if a.pointer != nil && a.pointer.row != nil {
		row := *a.pointer.row
		if len(row.dims) < 2 || len(row.extents) != len(row.dims)+1 {
			return false
		}
		l := *a.pointer
		l.row = nil
		if len(row.dims) > 2 {
			row.dims = row.dims[1:]
			row.extents = row.extents[1:]
			l.row = &row
		} else if row.stored != 0 {
			l = row.elementPointer()
		}
		x.table = a.table
		if x.kind == exIndirect {
			x.rowAction = dereferenceRow
		}
		x.kind, x.typ, x.base, x.pointer = exSubrow, a.typ, a.base, &l
		return true
	}
	if a.pointer == nil || a.pointer.record.tag != "" || a.pointer.pointee == Void {
		return false
	}
	x.typ = a.pointer.pointee
	if x.typ == boolPointee {
		x.typ = Byte
	}
	x.modifiable = !a.pointer.stored.constant()
	return true
}

func realOperator(op Operation) bool {
	switch op {
	case OpAdd, OpSub, OpMul, OpDiv, OpEq, OpNe, OpLt, OpLe, OpGt, OpGe:
		return true
	}
	return false
}

// C promotes shift operands independently. Comparisons convert both operands
// to the common arithmetic type and yield int even for floating operands.
type arithmeticTypes struct{ left, right, result Type }

func usualArithmetic(op Operation, a, b Type) arithmeticTypes {
	if (a.real() || b.real()) && !realOperator(op) {
		return arithmeticTypes{}
	}
	if op == OpShl || op == OpShr {
		return arithmeticTypes{max(Int, a), max(Int, b), max(Int, a)}
	}
	common := max(Int, a, b)
	result := common
	switch op {
	case OpEq, OpNe, OpLt, OpGt, OpLe, OpGe:
		result = Int
	}
	return arithmeticTypes{common, common, result}
}

func compatiblePointers(a, b *checkedExpr) bool {
	if a.pointer == nil || b.pointer == nil || a.ctype == nil || b.ctype == nil {
		return false
	}
	t, u := a.ctype.decay(), b.ctype.decay()
	return t.kind == cPointer && u.kind == cPointer && compatibleTargets(t, u)
}

func (p *frontend) checkSize(s *parse.Expr, depth int) *checkedExpr {
	var t *sourceType
	if s.TypeName != nil {
		name := s.TypeName
		switch s.At.Text {
		case "__djnz51_offsetof":
			spec := p.resolveSpec(&name.Specifiers)
			if spec.tag == "" || len(spec.dimensions()) != 0 || incompleteFields(spec.fields) || len(name.Abstract.Ops) != 0 {
				p.fail(s.At, "offsetof requires a struct or union type")
				return nil
			}
			n := p.memberOffset(spec, s.Path)
			if p.failed {
				return nil
			}
			return &checkedExpr{kind: exLiteral, typ: Uint, bits: n, at: s.At}
		case "_Alignof", "alignof":
			t = p.namedType(name)
			if !completeObject(t) {
				p.fail(s.At, "alignment requires an object type")
				return nil
			}
			return &checkedExpr{kind: exLiteral, typ: Uint, bits: 1, at: s.At}
		default:
			t = p.namedType(name)
			if t == nil || p.failed {
				return nil
			}
			if t.kind == cArray && !completeObject(t) {
				p.fail(s.At, "sizeof incomplete array")
				return nil
			}
			if t.variableArray() {
				d := p.typeArray(t, s.At, maxObjectSize)
				if p.failed || len(d.extents) == 0 {
					return nil
				}
				return &checkedExpr{kind: exSize, typ: Uint, at: s.At, size: d.extents[0], effects: append(t.effects, d.effects...)}
			}
		}
		if t.kind == cScalar && t.scalar == Void {
			p.fail(s.At, "sizeof void is unsupported")
			return nil
		}
	} else {
		if s.At.Text != "sizeof" {
			return nil
		}
		if s.Left.Kind == parse.ExprName && s.Left.At.Text != "__func__" {
			if d, ok := p.lookup(s.Left.At); ok && d.incomplete {
				p.fail(s.At, "sizeof incomplete array")
				return nil
			}
		}
		t = p.operandTypeFor(s.Left, depth, sizeOperand)
		if p.failed {
			return nil
		}
		if t == nil {
			if r := p.checkRecord(s.Left, depth+1); r != nil {
				return &checkedExpr{kind: exLiteral, at: s.At, typ: Uint, bits: uint64(r.object.elementSize())}
			}
			if s.Left.Kind == parse.ExprMember {
				if v := p.checkMember(s.Left, depth+1); v != nil && v.place != nil && v.place.bits.width == 0 {
					return &checkedExpr{kind: exLiteral, at: s.At, typ: Uint, bits: uint64(v.typ.Width())}
				}
			}
		}
	}
	if t != nil && t.kind == cRecord && incompleteFields(t.record.fields) {
		p.fail(s.At, "incomplete aggregate type")
		return nil
	}
	if t != nil && t.kind == cArray && !completeObject(t) {
		p.fail(s.At, "sizeof incomplete array")
		return nil
	}
	if t != nil && t.variableArray() {
		x := &checkedExpr{kind: exSize, typ: Uint, at: s.At, size: t.runtime}
		// C11 6.5.3.4p2 evaluates a VLA operand. Evaluate the row
		// address normally so either operand of [] can supply the pointer.
		if s.Left != nil && s.Left.Kind != parse.ExprName {
			row := p.checkExpression(s.Left, depth+1)
			if row == nil || row.pointer == nil {
				return nil
			}
			if row.kind == exSubrow {
				x.size = row.left.pointer.row.extents[1]
			}
			x.effects = []typeEffect{{operand: row}}
		}
		return x
	}
	if t == nil || t.kind == cFunction {
		return nil
	}
	size := t.size(p.pointerType())
	if size > maxObjectSize {
		p.fail(s.At, "size exceeds size_t")
		return nil
	}
	if size == 0 {
		return nil
	}
	return &checkedExpr{at: s.At, kind: exLiteral, typ: Uint, bits: uint64(size)}
}

// A call without a visible prototype fixes its ABI from the arguments.
// Keep the inferred signature local to this call. Later declarations and
// definitions must agree with it, including across translation units.
func (p *frontend) unprototypedArguments(d *declaration, x *checkedExpr, s *parse.Expr, depth int) bool {
	d.parameterInfo = &parameterInfo{}
	for k, arg := range s.Args {
		v := p.checkExpression(arg, depth+1)
		param := &formalType{}
		var typ Type
		switch {
		case v.scalar():
			typ = max(Int, v.typ)
			if typ.real() {
				typ = max(Double, typ)
			}
			param.ctype = &sourceType{scalar: typ}
		case v != nil && (v.pointer != nil || v.cb != nil) && v.ctype != nil:
			spec := p.typeDeclaration(unqualifiedValue(v.ctype), arg.At)
			param.lvalue = spec.objectSlot()
			typ = spec.typ
			if spec.stored != 0 {
				typ = p.pointerType()
				// The future definition must accept a full address even
				// when its local parameter could use a base-relative offset.
				p.module.full = append(p.module.full, formal(d.name, k))
			}
		default:
			r := p.checkRecord(arg, depth+1)
			if r == nil {
				return false
			}
			param.record = r.object.recordType()
			param.ctype = r.object.sourceType()
			typ = p.pointerType()
			v = &checkedExpr{kind: exRecordArgument, at: arg.At, record: r}
		}
		d.formals[k] = param
		d.params = append(d.params, typ)
		x.args = append(x.args, v)
	}
	d.unspecified = false
	d.ctype = d.functionType(d.ctype.element)
	return !p.failed

}

func (p *frontend) checkCall(s *parse.Expr, depth int, recordResult bool) *checkedExpr {
	if depth >= 512 {
		return nil
	}
	x := &checkedExpr{kind: exCall}
	child := func(e *parse.Expr) *checkedExpr { return p.checkExpression(e, depth+1) }
	callee := s.Left
	for callee.Kind == parse.ExprGeneric {
		a := p.selectAssociation(callee, depth+1)
		if a == nil {
			return nil
		}
		// Resolve a shadowed callee in its arm, then check the arguments
		// in the enclosing scope after all associations.
		if a.names != nil || a.checked != nil {
			break
		}
		callee = a.Value
	}
	id := callee.At
	if callee.Kind == parse.ExprName && strings.HasPrefix(id.Text, atomicPrefix) {
		return p.checkAtomic(id, s.Args, depth+1)
	}
	if !recordResult && callee.Kind == parse.ExprName {
		switch id.Text {
		case "__djnz51_ckd_add", "__djnz51_ckd_sub", "__djnz51_ckd_mul":
			op := map[string]Operation{"__djnz51_ckd_add": OpAdd, "__djnz51_ckd_sub": OpSub, "__djnz51_ckd_mul": OpMul}[id.Text]
			return p.checkIntegerOperation(id, op, s.Args, depth)
		case "__halt", "__djnz51_nop", "__djnz51_irq_save", "__djnz51_irq_restore", "__djnz51_parity", "__djnz51_test_and_clear":
			return p.checkIntrinsic(id, s.Args, depth)
		case "__djnz51_assert":
			if len(s.Args) < 2 || len(s.Args) > 3 || s.Args[0].Kind != parse.ExprString {
				p.fail(id, "expected assertion text and condition")
				return nil
			}
			test := child(s.Args[1])
			if test == nil || test.typ == Void {
				return nil
			}
			x := &checkedExpr{kind: exAssert, at: id, typ: Void, left: test, stringArg: p.stringParts(s.Args[0].Strings)}
			if len(s.Args) == 3 {
				h := s.Args[2]
				if h.Kind != parse.ExprCall || h.Left.Kind != parse.ExprName || len(h.Args) != 0 {
					p.fail(h.At, "expected assertion handler call")
					return nil
				}
				d, ok := p.lookup(h.Left.At)
				if !ok || !d.function || d.typ != Void || len(d.params) != 0 || d.variadic || d.tag != "" {
					p.fail(h.Left.At, "assertion handler must be declared void %s(void)", h.Left.At.Text)
					return nil
				}
				x.right = child(h)
				if x.right == nil {
					return nil
				}
			} else {
				p.module.assertions = append(p.module.assertions, x)
			}
			return x
		}
	}
	var d declaration
	if callee.Kind == parse.ExprName && id.Text != "__func__" {
		d, _ = p.lookup(id)
	}
	if !d.function {
		v := child(callee)
		if v != nil && v.cb != nil && v.cb.target != nil && sameCallback(v.cb.sig, v.cb.target) {
			// A cast back to the original signature can call directly.
			d = *v.cb.target
		} else {
			if v == nil || v.cb == nil || v.flow == "" && !v.cb.cast {
				if callee.Kind == parse.ExprName {
					if d.callback != nil {
						p.fail(id, "expected dereference of callback pointer")
					} else if id.Text == "__djnz51_require" {
						p.fail(id, "use __djnz51_consteval_assert instead of __djnz51_require")
					} else if !strings.HasPrefix(id.Text, "__djnz51_") || id.Text == "__djnz51_consteval_assert" {
						p.fail(id, "%q is not a declared function", id.Text)
					}
				}
				return nil
			}
			x.left = v
			id = v.at
			d = *v.cb.sig
			key := v.flow
			if v.cb.cast {
				key = p.localName("dispatch")
			}
			d.name = "callback." + key
		}
	}
	if d.unspecified && !strings.HasPrefix(id.Text, "__djnz51_") {
		if len(s.Args) > maxNamedParams || (d.tag != "") != recordResult || !p.unprototypedArguments(&d, x, s, depth) {
			return nil
		}
		if x.left == nil {
			d.pos = id
			p.constrainExternal(d)
		}
	}
	if !d.unspecified && (len(s.Args) < len(d.params) || !d.variadic && len(s.Args) != len(d.params)) {
		p.fail(id, "expected %d arguments for %s", len(d.params), id.Text)
		return nil
	}
	if d.callback != nil || d.unspecified && len(s.Args) > 0 || (d.tag != "") != recordResult || callee.Kind == parse.ExprName && strings.HasPrefix(id.Text, "__djnz51_") {
		return nil
	}
	x.call, x.at, x.typ = &d, id, d.typ
	if d.ctype != nil {
		x.ctype = d.ctype.element
	}
	if d.callbackResult != nil {
		x.flow = d.name + ".result"
	}
	if d.callbackResult != nil && d.stored == 0 {
		x.cb = &callbackRef{sig: d.callbackResult}
	} else if d.stored != 0 {
		l := d.pointerSlot()
		x.pointer = &l
	}
	if len(x.args) > 0 {
		return x
	}
	var extraBytes int
	for k, arg := range s.Args {
		if k >= len(d.params) {
			v := child(arg)
			if !v.scalar() && (v == nil || v.pointer == nil && v.cb == nil) {
				r := p.checkRecord(arg, depth+1)
				if r == nil {
					return nil
				}
				v = &checkedExpr{kind: exRecordArgument, at: arg.At, record: r}
			}
			typ := max(Int, v.typ)
			if v.record != nil || v.pointer != nil {
				typ = p.pointerType()
			} else if typ.real() {
				typ = max(Double, typ)
			}
			extraBytes += typ.Width()
			if extraBytes > 256 {
				p.fail(v.at, "variadic argument block exceeds 256 bytes")
				return nil
			}
			x.args = append(x.args, v)
			continue
		}

		paramType := d.formalType(k)
		if param := paramType.record; param.tag != "" && paramType.stored == 0 {
			r := p.checkRecord(arg, depth+1)
			if r == nil || !param.matches(r.object.recordType()) {
				p.fail(arg.At, "incompatible struct argument")
				return nil
			}
			x.args = append(x.args, &checkedExpr{kind: exRecordArgument, at: arg.At, record: r})
			continue
		}
		v := p.assignmentValue(child(arg), paramType.lvalue, "argument")
		if v == nil {
			return nil
		}
		x.args = append(x.args, v)
	}
	if (id.Text == "printf" || id.Text == "sprintf") && x.left == nil && !d.inlineOnly && d.libraryHeader == "<djnz51/stdio.h>" {
		d = p.specializeFormat(d, id.Text, x.args)
	}
	return x
}

// Attach the source type before the parent applies conversions. The
// storage plan on x may use a narrower offset than the pointer's C type.
func (p *frontend) checkExpression(s *parse.Expr, depth int) *checkedExpr {
	if depth == 0 && p.initOperands != nil {
		if x := p.initOperands[s]; x != nil {
			return x
		}
	}
	x := p.checkOperation(s, depth)
	if x == nil || x.ctype != nil {
		return x
	}
	a := x.left
	switch x.kind {
	case exName:
		x.ctype = p.sourceName(x.at)
		if x.array != nil {
			x.flow = x.array.name
		} else if x.place != nil {
			x.flow = x.place.name
		}
	case exIndex, exSubrow, exIndirect:
		if a != nil && a.ctype != nil {
			x.ctype = a.ctype.decay().element
			x.flow = a.flow
		}
	case exPostUpdate, exUpdate, exAssign:
		x.ctype = unqualifiedValue(a.ctype)
		x.flow = a.flow
	case exBinary:
		if x.pointer != nil {
			x.ctype = unqualifiedValue(a.ctype)
			x.flow = a.flow
		}
	case exCompound:
		x.ctype = x.literal.object.sourceType()
	}
	if x.ctype == nil && x.pointer != nil {
		x.ctype = x.pointer.ctype
	}
	if x.ctype == nil && x.pointer == nil {
		x.ctype = &sourceType{scalar: pointedType(x.typ, x.boolean)}
	}
	if t := x.ctype; t != nil && t.kind == cPointer && t.element.kind == cFunction {
		x.cb = &callbackRef{sig: t.element.signature}
	}
	return x
}

// Resolve the destination once, independent of the spelling of the type
// name. Function pointers keep their selector across explicit casts.
func (p *frontend) checkCast(s *parse.Expr, x *checkedExpr) *checkedExpr {
	a := x.left
	dst := x.ctype
	if dst.kind == cScalar && dst.scalar == Void {
		return x
	}
	if a.typ == Void {
		return nil
	}
	if dst.kind == cPointer && dst.element.kind == cFunction {
		if a.cb == nil && !p.nullPointerConstant(a) {
			return nil
		}
		x.typ = Uint
		x.flow = a.flow
		x.cb = &callbackRef{sig: dst.element.signature, cast: true}
		if a.cb != nil {
			x.cb.target = a.cb.target
		} else {
			x.kind = exLiteral
		}
		return x
	}
	if a.cb != nil && !(dst.kind == cScalar && dst.scalar == boolPointee) {
		return nil
	}
	switch dst.kind {
	case cPointer:
		if a.typ.real() {
			return nil
		}
		if a.pointer != nil && a.pointer.atomicTarget != 0 || dst.element.atomic != 0 {
			return nil
		}
		d := p.typeDeclaration(dst, s.At)
		if p.failed || d.stored == 0 {
			return nil
		}
		l := d.pointerSlot()
		if p.model.FarPointers && a.scalar() && a.typ.Width() < p.pointerType().Width() && !l.stored.constant() && !p.nullPointerConstant(a) {
			p.warn(s.At, "narrow integer converted to a writable far pointer lacks a RAM space tag, use uintptr_t with the intended address space")
		}
		x.ctype, x.typ, x.pointer, x.effects, x.flow = d.ctype, p.pointerType(), &l, d.effects, a.flow
	case cScalar:
		if a.pointer != nil && dst.scalar.real() {
			p.fail(s.At, "cannot convert pointer to floating point")
			return nil
		}
		if a.pointer != nil && dst.scalar != boolPointee && dst.scalar.Width() < p.pointerType().Width() {
			p.warn(s.At, "pointer cast discards address or memory-space bits, convert through uintptr_t for an explicit offset")
		}
		x.typ = dst.scalar
		x.effects = dst.effects
		if x.typ == boolPointee {
			x.typ, x.boolean = Byte, true
		}
	default:
		return nil
	}
	return x
}

// C defines either subscript order by addition and indirection.
func pointerOperands(a, b *checkedExpr) (*checkedExpr, *checkedExpr) {
	if a.scalar() && b != nil && b.pointer != nil {
		return b, a
	}
	return a, b
}

func (p *frontend) invalidUpdate(x *checkedExpr) {
	if x.kind == exIndex && x.left.array != nil && x.left.kind == exName {
		x = x.left
	}
	at := x.at
	switch {
	case x.kind == exFunction:
		p.fail(at, "%q is a function", at.Text)
	case x.cb != nil:
		p.fail(at, "invalid callback update")
	case x.array != nil && !x.array.readOnly:
		p.fail(at, "expected a modifiable object, found array %q", at.Text)
	case x.kind == exName:
		if owner, _ := p.parameter(at.Text); owner != nil {
			p.fail(at, "assignment to const parameter")
		} else if _, ok := p.local(at.Text); ok {
			p.fail(at, "assignment to const local %q", at.Text)
		} else {
			p.fail(at, "assignment to const object")
		}
	case !x.addressable():
		p.fail(at, "expected a modifiable lvalue")
	default:
		p.fail(at, "cannot write through pointer to const")
	}
}
