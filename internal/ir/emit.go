package ir

func (p *lowerer) pc() int { return len(p.fn.Code) }

func (p *lowerer) emit(i Inst) int {
	pc := p.pc()
	p.fn.Code = append(p.fn.Code, i)
	return pc
}

func (p *lowerer) value(t Type, i Inst) int {
	i.Dst = -1
	if t != Void {
		i.Dst = len(p.fn.Temps)
		p.fn.Temps = append(p.fn.Temps, t)
	}
	p.emit(i)
	return i.Dst
}

func (p *lowerer) convert(x int, t Type, pos token) int {
	if x < 0 {
		p.invalidPlan(pos, "void expression used as a value")
		return -1
	}
	if p.fn.Temps[x] == t {
		return x
	}
	return p.value(t, Inst{Op: OpConv, X: x, Line: pos.Line})
}

func (p *lowerer) testValue(header int, at token, x int) int {
	if x < 0 {
		p.invalidPlan(at, "void condition")
		return -1
	}
	if p.fn.Temps[x].real() {
		x = p.boolean(x, at)
	}
	if p.pc() == header+1 && p.fn.Code[header].Op == OpConst {
		value := p.fn.Code[header].Value
		p.fn.Code = p.fn.Code[:header]
		p.fn.Temps = p.fn.Temps[:x]
		if value != 0 {
			return -1
		}
		return p.emit(Inst{Op: OpJmp, Line: at.Line})
	}
	return p.emit(Inst{Op: OpJz, X: x, Line: at.Line})
}

// HaltTrap distinguishes intentional completion from failed runtime checks.
const HaltTrap = "Program finished"

func (p *lowerer) trap(line int, reason string) {
	p.emit(Inst{Op: OpJmp, Target: p.pc(), Line: line, InstExtra: &InstExtra{TrapReason: reason}})
}

func (p *lowerer) patch(jumps ...int) {
	for _, j := range jumps {
		p.fn.Code[j].Target = p.pc()
	}
}

func (p *lowerer) require(at token, v *checkedExpr, message string) {
	x := p.lowerExpression(v)
	if p.failed {
		return
	}
	if p.fn.Temps[x].real() {
		x = p.boolean(x, at)
	}
	i := Inst{Op: OpRequire, InstExtra: &InstExtra{Message: message}, Dst: -1, X: x, Line: at.Line}
	if at.File != p.fn.File {
		i.Origin = at.File
	}
	p.emit(i)
}

func (p *lowerer) promote(x int, op token) int {
	if x < 0 {
		p.invalidPlan(op, "void operand")
		return -1
	}
	if p.fn.Temps[x].real() {
		p.invalidPlan(op, "expected integer operand")
		return -1
	}
	if p.fn.Temps[x].IsByte() {
		return p.convert(x, Int, op)
	}
	return x
}

func (p *lowerer) binary(code Operation, op token, x, y int) int {
	if x < 0 || y < 0 {
		p.invalidPlan(op, "void operand")
		return -1
	}
	return p.lowerArithmetic(code, op, x, y, usualArithmetic(code, p.fn.Temps[x], p.fn.Temps[y]))
}

// A lowerer has no syntax tree, source scopes or tag namespace.
type lowerer struct {
	phaseContext
	callbacks    *callbackGraph
	labels       functionLabels
	switches     map[int][]Inst
	loop         *loopTargets
	boolReturn   bool
	program      *Program
	fn           *Func
	wide         map[string]bool
	addresses    *addressPlan
	reservations map[string]reservation
}

// Guard internal value and width invariants without consulting the source.
// The checker diagnoses invalid operands before the module is lowered.
func (p *lowerer) invalidPlan(at token, detail string, args ...any) {
	p.fail(at, "internal error in checked plan: "+detail, args...)
}

// A lowering pass can request constants in instruction order without
// invalidating its program counters. Branches must enter before the constant.
type constantInsertions []constantInsertion
type constantInsertion struct {
	pc   int
	inst Inst
}

func (c *constantInsertions) before(f *Func, pc int, t Type, value uint64) int {
	i := f.Code[pc]
	dst := len(f.Temps)
	f.Temps = append(f.Temps, t)
	*c = append(*c, constantInsertion{pc, Inst{Op: OpConst, Dst: dst, Value: value, Line: i.Line, Origin: i.Origin}})
	return dst
}

func (c constantInsertions) apply(f *Func) []int {
	if len(c) == 0 {
		return nil
	}
	code := make([]Inst, 0, len(f.Code)+len(c))
	targets := make([]int, len(f.Code))
	for pc, i := range f.Code {
		targets[pc] = len(code)
		for len(c) > 0 && c[0].pc == pc {
			code = append(code, c[0].inst)
			c = c[1:]
		}
		code = append(code, i)
	}
	for pc, i := range code {
		if i.Op == OpJmp || i.Op == OpJz {
			code[pc].Target = targets[i.Target]
		}
	}
	f.Code = code
	return targets
}
