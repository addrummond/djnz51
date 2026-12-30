package ir

import (
	"fmt"
	"slices"
)

func (p *lowerer) mergeConditional(at token, no []int, yes int, logical bool, second func() int) int {
	// Reserve the conversion and store before emitting the second arm.
	conv := p.pc()
	if yes >= 0 {
		p.value(p.fn.Temps[yes], Inst{Op: OpConv, X: yes, Line: at.Line})
		p.emit(Inst{Op: OpStore, Line: at.Line})
	}
	done := p.emit(Inst{Op: OpJmp, Line: at.Line})
	p.patch(no...)
	other := second()
	if p.failed {
		return -1
	}
	if (yes < 0) != (other < 0) {
		p.fail(at, "incompatible conditional operands")
		return -1
	}
	if yes < 0 {
		p.patch(done)
		return -1
	}
	typ := max(Int, p.fn.Temps[yes], p.fn.Temps[other])
	name := fmt.Sprintf("@conditional.%s.%d", p.fn.Name, typ)
	// Keep the 0..1 bound of logical results independent of numeric
	// conditionals that happen to use the same promoted integer type.
	if logical {
		name += ".logical"
	}
	if !slices.ContainsFunc(p.fn.Locals, func(l Global) bool { return l.Name == name }) {
		p.fn.Locals = append(p.fn.Locals, Global{Name: name, Type: typ})
	}
	tmp := p.fn.Code[conv].Dst
	p.fn.Temps[tmp] = typ
	p.fn.Code[conv+1].Name = name
	p.fn.Code[conv+1].X = tmp
	other = p.convert(other, typ, at)
	p.emit(Inst{Op: OpStore, Name: name, X: other, Line: at.Line})
	p.patch(done)
	return p.value(typ, Inst{Op: OpLoad, Name: name, Line: at.Line})
}
