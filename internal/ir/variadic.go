package ir

import (
	"fmt"

	"github.com/addrummond/djnz51/internal/parse"
)

// A copied va_list can reach any consumer. Merge selectors passed
// through ellipses and filter by the restored signature at each call.
const variadicSelectors = "@variadic.selectors"

func (p *lowerer) lowerVariadic(id token, args []*checkedExpr) int {
	var pack structParam
	pack.tag = "@varargs"
	size := 0
	var base string
	for k, a := range args {
		var x int
		switch {
		case a.cb != nil:
			x = p.lowerCallback(a, variadicSelectors)
		case a.record != nil:
			src := p.lowerRecord(a.record)
			tmp := p.recordTemp(a.record.object.recordType(), a.at)
			p.copyRecord(tmp, src, a.at)
			x = p.recordBase(tmp, a.at)
		default:
			x = p.lowerExpression(a)
			if a.pointer != nil {
				x = p.address(a.base, x, a.at)
			} else {
				x = p.promoteArgument(x, a.at)
			}
		}
		if p.failed || x < 0 {
			return -1
		}
		typ := p.fn.Temps[x]
		arg := accessType{scalar: typ}
		if a.cb != nil || a.record != nil {
			arg = accessType{}
		} else if a.pointer != nil {
			arg = argumentType(typ, a.ctype)
			arg.pointer = true
		}
		if typ.real() {
			p.program.hasRealVarargs = true
		}
		if size == 0 {
			base = fmt.Sprintf("@%s.va.%d", p.fn.Name, p.pc())
		}
		p.program.rememberType(base, size, typedObject{typ: arg, at: a.at, arg: k + 1})
		f := field{name: fmt.Sprint(size), typ: typ}
		pack.fields = append(pack.fields, f)
		p.store(memberSlot(f, base), x, id)
		size += typ.Width()
	}
	if p.failed {
		return -1
	}
	if size == 0 {
		base = fmt.Sprintf("@%s.va.%d", p.fn.Name, p.pc())
	}
	p.program.rememberType(base, size, typedObject{at: id, arg: len(args) + 1, end: true})
	if size == 0 {
		return p.value(p.pointerType(), Inst{Op: OpConst, Line: id.Line, access: &typedAccess{emptyPack: base}})
	}
	d := pack.layout()
	d.name, d.pos = base, id
	p.defineObject(d)
	p.fn.Objects[len(p.fn.Objects)-1].Variadic = true
	return p.recordBase(directRecord(d), id)
}

func (p *lowerer) lowerVAArg(list lvalue, typ Type, source *sourceType, at token) int {
	ptr := p.load(list, at)
	step := p.value(p.pointerType(), Inst{Op: OpConst, Value: uint64(typ.Width()), Line: at.Line})
	next := p.value(p.pointerType(), Inst{Op: OpAdd, X: ptr, Y: step, Line: at.Line})
	p.store(list, next, at)
	return p.value(typ, Inst{
		Op: OpIndLoad, X: ptr, Line: at.Line, VAArg: true, realVAArg: typ.real(),
		access: &typedAccess{at: at, typ: argumentType(typ, source)},
	})
}

func (p *lowerer) promoteArgument(x int, at token) int {
	if x >= 0 && p.fn.Temps[x].real() {
		return p.convert(x, max(Double, p.fn.Temps[x]), at)
	}
	return p.promote(x, at)
}

// A va_list cursor is a writable object even when the value produced by
// va_arg is discarded. Validate the binding before emitting any loads.
func (p *frontend) checkCursor(e *parse.Expr, write bool) *checkedExpr {
	if e == nil {
		return nil
	}
	v := p.checkExpression(e, 0)
	if v.scalar() && v.ctype != nil && v.ctype.vaList && v.addressable() && (!write || v.modifiable) {
		return v
	}
	p.fail(e.At, "expected va_list variable")
	return nil
}

type cursorAction struct {
	dst, src *checkedExpr
	at       token
	param    int
}

func (p *lowerer) lowerCursor(c *cursorAction) {
	dst := p.lowerPlace(c.dst)
	if c.param < 0 { // va_end evaluates the designator without writing it.
		return
	}
	var src lvalue
	if c.src != nil {
		src = p.lowerPlace(c.src)
	} else {
		src = p.paramSlot(c.param)
	}
	p.store(dst, p.load(src, c.at), c.at)
}

func (p *frontend) checkCursorCall(e *parse.Expr) *cursorAction {
	if e.Left.Kind != parse.ExprName || len(e.Args) == 0 {
		return nil
	}
	at := e.Left.At
	switch at.Text {
	case "__djnz51_va_start", "__djnz51_va_end", "__djnz51_va_copy":
	default:
		return nil
	}
	dst := p.checkCursor(e.Args[0], true)
	if dst == nil {
		return nil
	}
	switch at.Text {
	case "__djnz51_va_start":
		if !p.signature.variadic {
			p.fail(at, "va_start requires a variadic function")
			return nil
		}
		k := len(p.signature.params) - 1
		if p.signature.tag != "" {
			k--
		}
		if len(e.Args) > 2 {
			return nil
		}
		if len(e.Args) == 1 {
			p.extension(at, "C11 requires the final named parameter in va_start")
		}
		if len(e.Args) == 2 {
			last := e.Args[1]
			if n, ok := p.params[last.At.Text]; last.Kind != parse.ExprName || !ok || n != k-1 {
				p.fail(last.At, "expected final named parameter of variadic function")
				return nil
			}
		}
		return &cursorAction{at: at, dst: dst, param: k}
	case "__djnz51_va_copy":
		if len(e.Args) != 2 {
			return nil
		}
		src := p.checkCursor(e.Args[1], false)
		if src == nil {
			return nil
		}
		return &cursorAction{at: at, dst: dst, src: src}
	case "__djnz51_va_end":
		if len(e.Args) == 1 {
			return &cursorAction{at: at, dst: dst, param: -1}
		}
	}
	return nil
}

// A copied va_list may reach a consumer through any function, so take
// the union over every pack in the program. If none contains a floating
// argument, a floating va_arg cannot execute in a defined C program.
// Stop at that fetch, preserving earlier side effects and alternate entries.
func (p *Program) pruneVariadicReads() error {
	if p.hasRealVarargs {
		return nil
	}
	for n := range p.Funcs {
		f := &p.Funcs[n]
		changed := false
		for pc, i := range f.Code {
			if i.realVAArg {
				f.Code[pc] = Inst{Op: OpJmp, Target: pc, Line: i.Line, InstExtra: &InstExtra{TrapReason: "no floating-point variadic argument"}}
				changed = true
			}
		}
		if changed {
			if err := f.trim(); err != nil {
				return err
			}
		}
	}
	return nil
}
