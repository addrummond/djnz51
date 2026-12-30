package ir

import (
	"fmt"
	"strings"

	"github.com/addrummond/djnz51/internal/parse"
)

// Placement is a whole-program decision. Keep addresses symbolic until
// ordinary address lowering knows both the memory space and byte offset.
type AddressInit struct {
	Destination, Base string
	Offset, Addend    int
}

// Check the same conversion as a runtime initializer. The only extra
// constraint is that the address must reduce to a symbol and an addend.
func (p *frontend) staticPointer(d declaration, l lvalue, offset int, e *parse.Expr, x *checkedExpr, at token) uint64 {
	if x == nil {
		x = p.checkExpression(e, 0)
	}
	if x == nil {
		p.fail(at, "expected address constant")
		return 0
	}
	// Compound literal writes already have their destination type.
	// A converted null pointer is no longer an integer expression.
	if x.kind == exLiteral && x.pointer != nil && x.bits == 0 {
		return 0
	}
	v := x
	for v.kind == exCast && v.pointer != nil {
		v = v.left
	}
	if integerConstantTree(v) {
		n, t := p.constantTreeValue(v)
		if x == v && n != 0 {
			p.fail(at, "expected null pointer constant")
			return 0
		}
		if x != v && !p.matchesSlot(x, l) {
			p.fail(at, "incompatible pointer initializer")
			return 0
		}
		return uint64(signedValue(n, t)) & p.pointerType().mask()
	}
	if x.pointer == nil || !p.matchesSlot(x, l) {
		if x.pointer != nil {
			p.pointerCompatible(at, l.targetQualifiers(), l.pointee, x.pointer.targetQualifiers(), x.pointer.pointee)
		}
		p.fail(at, "incompatible pointer initializer, expected address of compatible static object")
		return 0
	}
	r := AddressInit{Destination: d.name, Offset: offset}
	if !p.addressConstant(&r, x, false) {
		p.fail(at, "expected address constant")
		return 0
	}
	if r.Addend < 0 || r.Addend > maxObjectSize {
		p.fail(at, "address outside static array")
		return 0
	}
	if l.callbackKey != "" {
		p.module.aliases = append(p.module.aliases, [2]string{l.callbackKey, x.flow})
	}
	p.module.Addresses = append(p.module.Addresses, r)
	return 0
}

func (p *frontend) staticLiteral(local *checkedLocal, at token) declaration {
	if p.actionPlan != nil {
		p.fail(at, "automatic compound literal in static initializer")
		return declaration{}
	}
	obj := local.object
	obj.static = true
	obj.name = fmt.Sprintf("literal.object.%d", len(p.module.objects))
	obj.pos = at
	obj.pos.Text = obj.name
	p.planObject(obj)
	return obj
}

func (p *frontend) constantRecord(r *AddressInit, c *checkedRecord) bool {
	if c == nil || c.call != nil || c.condition != nil || c.lhs != nil || c.before != nil {
		return false
	}
	d := c.object
	switch {
	case c.parent != nil:
		if !p.constantRecord(r, c.parent) {
			return false
		}
		r.Addend += c.offset
	case c.base != nil:
		if !p.addressConstant(r, c.base, false) {
			return false
		}
	default:
		if c.literal != nil {
			d = p.staticLiteral(c.literal, c.at)
			p.saveInitial(d, p.staticBytes(d, initPlan{writes: c.literal.writes}))
		}
		if d.name == "" || strings.HasPrefix(d.name, "@") {
			return false
		}
		r.Base = d.storageBase()
	}
	stride := d.objectSize()
	for k, v := range c.indices {
		if !integerConstantTree(v) {
			return false
		}
		n, t := p.constantTreeValue(v)
		if c.base == nil {
			stride /= max(1, d.dimensions()[k])
		}
		r.Addend += int(signedValue(n, t)) * stride
	}
	return true
}

func (p *frontend) addressConstant(r *AddressInit, x *checkedExpr, address bool) bool {
	if x == nil {
		return false
	}
	switch {
	case x.recordArg != nil:
		return p.constantRecord(r, x.recordArg.target)
	case x.funcName:
		materializeFunctionName(&p.module.tables, x)
		r.Base = x.array.name
		return true
	case x.kind == exString:
		r.Base = poolString(&p.module.tables, x.stringArg)
		return true
	case x.kind == exCast:
		return p.addressConstant(r, x.left, false)
	case x.kind == exAddress:
		return p.addressConstant(r, x.left, true)
	case x.kind == exIndex || x.kind == exSubrow || x.kind == exBinary || x.kind == exIndirect:
		if !address && x.kind != exSubrow && x.kind != exBinary {
			return false
		}
		if !p.addressConstant(r, x.left, false) || x.left.ctype == nil {
			return false
		}
		if x.right == nil {
			return true
		}
		if !integerConstantTree(x.right) {
			return false
		}
		n, t := p.constantTreeValue(x.right)
		base := x.left.ctype
		delta := int(signedValue(n, t))
		if x.op == OpSub {
			delta = -delta
		}
		if base.kind == cArray && base.bound != 0 && (delta < 0 || delta > base.bound) {
			p.fail(x.at, "address outside static array")
			return false
		}
		r.Addend += delta * base.decay().element.size(p.pointerType())
		return true
	case !address && x.array == nil:
		return false
	case x.literal != nil:
		obj := p.staticLiteral(x.literal, x.at)
		p.saveInitial(obj, p.staticBytes(obj, initPlan{writes: x.literal.writes}))
		r.Base = obj.storageBase()
	case x.member != nil:
		m := x.member
		if !p.constantRecord(r, m.record) {
			return false
		}
		r.Addend += m.offset
	case x.array != nil:
		r.Base = x.array.name
	case x.place != nil:
		r.Base = x.place.name
	default:
		return false
	}
	return r.Base != "" && !strings.HasPrefix(r.Base, "@")
}
