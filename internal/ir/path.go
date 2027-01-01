package ir

import (
	"slices"
)

// A path follows one proven control flow through a function. A concrete
// call must finish without emitting code. An inline call emits into the
// caller's temporary namespace. A loop rebuilds the whole function, with
// fresh temporary IDs on every visit to an instruction.
type evalMode uint8

const (
	concreteCall evalMode = iota
	inlineCall
	expandLoop
)

type evalPath struct {
	*evaluator
	f     *Func
	mode  evalMode
	mem   evalMemory
	args  []evalValue
	depth int
	pure  bool

	visits   []int // Branch visits for listing diagnostics.
	returnID int
	site     Inst // inline call site
	code     []Inst
	temps    []Type
	ids      []int // source temporary to runtime temporary
}

func evalInputs(i Inst, vals []evalValue) (x, y evalValue) {
	if i.X >= 0 && i.X < len(vals) {
		x = vals[i.X]
	}
	if i.Y >= 0 && i.Y < len(vals) {
		y = vals[i.Y]
	}
	return x, y
}

// nextPC rejects traps and branches whose direction depends on runtime
// data. In particular, an object offset cannot be tested as an address.
func nextPC(i Inst, pc int, x evalValue) (int, bool) {
	if i.Trap() != "" {
		return 0, false
	}
	if i.Op == OpJz {
		if !x.known || x.base != "" {
			return 0, false
		}
		if x.bits != 0 {
			return pc + 1, true
		}
	}
	return i.Target, true
}

func (p *evalPath) run() (evalValue, bool) {
	vals := make([]evalValue, len(p.f.Temps))
	if p.mode != concreteCall {
		p.ids = make([]int, len(vals))
	}
	for pc, steps := 0, 0; pc < len(p.f.Code); steps++ {
		if p.mode == expandLoop && steps >= 512 {
			return evalValue{}, false
		}
		// Inline paths have no back edges and a separate body size limit.
		if p.mode != inlineCall {
			p.steps--
			if p.steps < 0 {
				p.reason = "evaluation step limit"
				return evalValue{}, false
			}
		}
		i := p.f.Code[pc]
		x, y := evalInputs(i, vals)
		var v evalValue
		switch i.Op {
		case OpJmp, OpJz:
			if p.visits != nil {
				p.visits[pc]++
			}
			next, ok := nextPC(i, pc, x)
			if !ok || p.mode == inlineCall && i.Target <= pc {
				return evalValue{}, false
			}
			pc = next
			continue
		case OpRet:
			if i.X < 0 {
				x = number(0)
			} else if p.mode == inlineCall {
				p.returnID = p.ids[i.X]
			}
			if p.mode == expandLoop {
				p.emit(i, vals, x)
			}
			return x, true
		case OpMetadata:
			if p.mode != concreteCall || !p.publish(p.f, i, vals) {
				return evalValue{}, false
			}
			pc++
			continue
		case OpRequire:
			if p.mode == expandLoop || !x.known || x.base != "" || x.bits == 0 {
				p.assertion = assertionDiagnostic(p.f, i, p.mode != expandLoop && x.known && x.base == "")
				p.reason = ""
				return evalValue{}, false
			}
			pc++
			continue
		case OpParam:
			v = p.args[i.Value]
			if p.mode == inlineCall {
				p.ids[i.Dst] = p.site.Args[i.Value]
			}
		case OpStore, OpAStore, OpIndStore:
			if !p.store(i, x, y) {
				return evalValue{}, false
			}
		case OpCall:
			switch p.mode {
			case inlineCall:
				return evalValue{}, false
			case concreteCall:
				var ok bool
				v, ok = p.call(i, vals, p.mem, p.depth+1)
				if !ok {
					if p.assertion == "" {
						p.reason = i.Name + " → " + p.reason
					}
					return evalValue{}, false
				}
				p.pure = false
			}
		case OpAsm, OpAsmOut:
			return evalValue{}, false
		case OpNop:
			if p.mode != expandLoop {
				return evalValue{}, false
			}
		default:
			var ok bool
			v, ok = p.value(i, x, y)
			if !ok {
				return evalValue{}, false
			}
		}
		if i.definesTemp() {
			vals[i.Dst] = v
		}
		if p.mode != concreteCall {
			p.emit(i, vals, v)
		}
		pc++
	}
	return evalValue{}, false
}

// Loops retain memory operations and only propagate private scalar
// stores. Inline helpers may read a caller's plan but never modify it.
func (p *evalPath) store(i Inst, x, y evalValue) bool {
	if p.mode == expandLoop {
		if i.Op == OpIndStore {
			return false
		}
		if i.Op != OpStore || p.owners[i.Name] != p.f.Name || p.exposed[i.Name] {
			return true
		}
	}
	if p.mode == inlineCall {
		if i.Op != OpStore || p.site.Dst >= 0 {
			return false
		}
		if _, ok := p.result.Registers[i.Name]; ok {
			return x.base == ""
		}
		if p.owners[i.Name] != p.f.Name {
			return false
		}
	}
	n := p.f.Temps[i.X].Width()
	dest := p.address(i, x, y, n)
	if !dest.known || !x.known && p.mode != expandLoop {
		return false
	}
	if p.owners[dest.base] != p.f.Name {
		if x.base != "" {
			return false
		}
		p.pure = false
	}
	p.mem.write(dest, n, x)
	return true
}

// A runtime value is usable only if the output can represent it. In
// particular, a symbolic pointer is never a numeric immediate.
func (p *evalPath) value(i Inst, x, y evalValue) (evalValue, bool) {
	v := p.expression(p.f, i, x, y, p.mem)
	switch p.mode {
	case concreteCall:
		switch i.Op {
		case OpLoad, OpALoad, OpAddr, OpIndLoad:
			if p.owners[i.Name] != p.f.Name {
				p.pure = false
			}
			if !v.known {
				p.reason = "read of external or uninitialized storage"
			}
		}
		return v, v.known
	case expandLoop:
		// Keep array reads even when the subscript becomes a constant.
		switch i.Op {
		case OpAddr, OpIndLoad:
			return evalValue{}, false
		case OpALoad:
			return evalValue{}, true
		}
		return v, true
	}
	switch i.Op {
	case OpAddr, OpALoad, OpLookup:
		return evalValue{}, false
	case OpLoad:
		if p.site.Dst >= 0 {
			return evalValue{}, false
		}
		if _, ok := p.result.Registers[i.Name]; ok {
			return evalValue{}, true
		}
		return v, v.known && p.owners[i.Name] == p.f.Name
	case OpIndLoad:
		return v, p.site.Dst < 0 && v.known && v.base == ""
	}
	if v.known {
		return v, true
	}
	// Reject failed constant arithmetic and operations that would need
	// the physical address of a pointer. Only inspect actual operands.
	if i.Op == OpConv {
		return v, !x.known
	}
	return v, x.base == "" && y.base == "" && (!x.known || !y.known)
}

func (p *evalPath) emit(i Inst, vals []evalValue, v evalValue) {
	if p.mode == inlineCall {
		if v.known || i.Op == OpParam {
			return
		}
		if i.Op == OpStore {
			if _, ok := p.result.Registers[i.Name]; !ok {
				return
			}
		}
		i.Line, i.Origin = p.site.Line, p.site.Origin
		if i.Region == nil {
			i.Region = p.site.Region
		}
	}
	if i.Op == OpCall {
		i.Args = slices.Clone(i.Args)
	}
	i.operands(func(id *int) {
		if p.mode == inlineCall && vals[*id].known {
			p.code = append(p.code, Inst{Op: OpConst, Dst: len(p.temps), Value: vals[*id].bits, Line: i.Line, Origin: i.Origin})
			p.temps = append(p.temps, p.f.Temps[*id])
			*id = len(p.temps) - 1
		} else {
			*id = p.ids[*id]
		}
	})
	if i.definesTemp() {
		p.ids[i.Dst] = len(p.temps)
		p.temps = append(p.temps, p.f.Temps[i.Dst])
		i.Dst = len(p.temps) - 1
		if v.known {
			i = Inst{Op: OpConst, Dst: i.Dst, Value: v.bits, Line: i.Line, Origin: i.Origin}
		}
	}
	p.code = append(p.code, i)
}
