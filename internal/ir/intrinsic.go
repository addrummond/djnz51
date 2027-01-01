package ir

import (
	"strings"

	"github.com/addrummond/djnz51/internal/asm51"
	"github.com/addrummond/djnz51/internal/parse"
)

func (p *frontend) checkIntrinsic(id token, args []*parse.Expr, depth int) *checkedExpr {
	name := strings.TrimPrefix(id.Text, "__")
	x := &checkedExpr{at: id, typ: Byte, boolean: true}
	switch name {
	case "halt", "djnz51_nop", "djnz51_irq_save":
		if len(args) != 0 {
			p.fail(id, "expected no arguments to %s", name)
			return nil
		}
		if name == "halt" {
			return &checkedExpr{kind: exHalt, at: id, typ: Void}
		}
		if name == "djnz51_nop" {
			return &checkedExpr{kind: exNop, at: id, typ: Void}
		}
		x.kind = exIRQSave
		return x
	}
	if len(args) != 1 {
		p.fail(id, "expected one argument to %s", name)
		return nil
	}
	v := p.checkExpression(args[0], depth+1)
	if !v.scalar() || v.typ.real() {
		p.fail(id, "%s requires an integer argument", name)
		return nil
	}
	switch name {
	case "djnz51_irq_restore":
		return &checkedExpr{kind: exIRQRestore, at: id, typ: Void, left: v}
	case "djnz51_parity":
		x.kind, x.left = exParity, v
	case "djnz51_test_and_clear":
		d, ok := p.lookup(v.at)
		_, local := p.local(v.at.Text)
		if v.kind != exName || !ok || !v.modifiable || !d.boolean || !d.volatile || d.atomic != 0 || d.threadLocal || local && !d.static {
			p.fail(id, "%s requires a writable sbit or a volatile bool with static storage", name)
			return nil
		}
		if r, reg := p.module.Registers[d.name]; reg {
			switch r.Address &^ 7 {
			case 0xd0, 0xe0, 0xf0:
				p.fail(id, "%s requires a peripheral bit outside PSW, ACC and B", name)
				return nil
			}
		} else {
			p.constrainRAM(d, "bit")
		}
		x.kind, x.base = exTestAndClear, d.name
	}
	return x
}

func (p *lowerer) bitIntrinsic(x *checkedExpr) int {
	at := x.at
	b := &asm51.Block{}
	i := Inst{Op: OpAsm, Dst: -1, Line: at.Line, InstExtra: &InstExtra{Block: b}}
	if x.kind == exParity {
		arg := p.convert(p.lowerExpression(x.left), Byte, at)
		i.Args = []int{arg}
		// MOV C,PSW.P reads the parity of the byte loaded into A.
		b.Rows = []asm51.Row{{Bytes: []byte{0xa2, 0xd0}}}
		b.Bindings = []asm51.Binding{{Kind: "a", Input: 0, Output: -1}, {Kind: "c", Input: -1, Output: 0}}
	} else {
		// Resolve the JBC operand after bit RAM placement.
		i.Name = x.base
		b.Bindings = []asm51.Binding{{Kind: "a", Input: -1, Output: 0}}
	}
	p.emit(i)
	return p.value(Byte, Inst{Op: OpAsmOut, Line: at.Line})
}
