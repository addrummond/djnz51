package ir

import (
	"strings"

	"github.com/addrummond/djnz51/internal/asm51"
	"github.com/addrummond/djnz51/internal/parse"
)

type asmArgument struct {
	value                 *checkedExpr
	output, read, boolean bool
	at                    token
}
type checkedAssembly struct {
	at    token
	args  []asmArgument
	block *asm51.Block
}

func (p *frontend) checkAssembly(a *parse.Assembly) *checkedAssembly {
	plan := &checkedAssembly{at: a.At}
	at := a.At
	template := string(p.stringParts(a.Template))
	var outputs, inputs int
	var params []asm51.Operand
	var clobbers []string
	for section, operands := range [][]parse.AsmOperand{a.Outputs, a.Inputs} {
		for _, operand := range operands {
			o := asm51.Operand{Name: operand.Name.Text, Input: -1, Output: -1}
			pos := operand.Constraint[0]
			c := string(p.stringParts(operand.Constraint))
			var x *checkedExpr
			arg := asmArgument{at: pos}
			if section == 0 {
				dst, read := p.asmOutput(pos, &c, operand.Value)
				if p.failed {
					return nil
				}
				o.Output = outputs
				outputs++
				arg.output, arg.read, arg.value = true, read, dst
				if read {
					x = dst
				}
			} else if c == "i" {
				v, t := p.integerConstant(operand.Value)
				if v > 255 && (!t.Signed() || int64(v) < -128 || int64(v) >= 0) {
					p.fail(pos, "assembly immediate outside byte range")
					return nil
				}
				value := byte(v)
				o.Immediate = &value
			} else {
				if value := p.checkExpression(operand.Value, 0); value.scalar() {
					x = value
					arg.value = x
				}
				if x == nil {
					p.fail(pos, "expected assembly input value")
					return nil
				}
			}

			if p.failed {
				return nil
			}
			o.Constraint = c
			if x != nil {
				arg.boolean = c == "bit" || c == "c"
				literal := x.byteConstant() && !arg.boolean
				if literal && (c == "" || strings.Contains(c, "i") && c != "bit") {
					value := byte(x.bits)
					o.Immediate = &value
				}
				if !x.typ.IsByte() && !literal && c != "c" && c != "bit" {
					p.fail(pos, "assembly input requires a byte (use an explicit cast)")
					return nil
				}
				o.Input = inputs
				inputs++
			}
			if arg.value != nil {
				plan.args = append(plan.args, arg)
			}
			params = append(params, o)
		}
	}
	for _, parts := range a.Clobbers {
		clobbers = append(clobbers, string(p.stringParts(parts)))
	}
	if p.failed {
		return nil
	}
	block, err := asm51.Bind(template, params, clobbers)
	if err != nil {
		p.fail(at, "inline assembly: %v", err)
		return nil
	}
	plan.block = block
	return plan
}

// Capture each output address once and save all results before any store.
func (p *lowerer) lowerAssembly(plan *checkedAssembly) {
	at, block := plan.at, plan.block
	var args []int
	var outs []lvalue
	var positions []token
	for _, a := range plan.args {
		var x int
		if a.output {
			l := p.lowerPlace(a.value)
			outs = append(outs, l)
			positions = append(positions, a.value.at)
			if !a.read {
				continue
			}
			x = p.load(l, a.value.at)
		} else {
			x = p.lowerExpression(a.value)
		}
		if a.boolean {
			x = p.boolean(x, a.at)
		}
		args = append(args, p.convert(x, Byte, a.at))
	}
	p.emit(Inst{Op: OpAsm, InstExtra: &InstExtra{Block: block}, Dst: -1, Args: args, Line: at.Line})
	results := make([]int, len(outs))
	for j := range outs {
		results[j] = p.value(Byte, Inst{Op: OpAsmOut, Line: at.Line})
	}
	for j, out := range outs {
		p.store(out, results[j], positions[j])
	}
}

func (p *frontend) asmOutput(pos token, c *string, expr *parse.Expr) (*checkedExpr, bool) {
	constraint := *c
	if constraint == "" || constraint[0] != '=' && constraint[0] != '+' {
		p.fail(pos, "assembly output requires = or +")
		return nil, false
	}
	*c = strings.TrimPrefix(constraint[1:], "&")
	id := expr.At
	x := p.checkExpression(expr, 0)
	if !x.scalar() || !x.addressable() {
		p.fail(id, "assembly output requires a byte lvalue")
		return nil, false
	}
	if !x.modifiable {
		p.fail(id, "assembly output is const")
		return nil, false
	}
	if !x.typ.IsByte() || x.pointer != nil {
		p.fail(id, "assembly output requires a byte lvalue")
		return nil, false
	}
	return x, constraint[0] == '+'
}
