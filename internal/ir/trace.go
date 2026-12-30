package ir

import (
	"slices"
	"strconv"
)

// LoopTrace retains the decisions of a successful whole-function trace.
// Source IDs are resolved against the current input on a linked cache hit.
type LoopTrace struct {
	Function   string
	Arguments  []string
	Guards     []int
	Iterations int
}

// Evaluate short loops whose control is independent of their runtime
// data. A specialized pointer parameter carries an offset within a known
// object. Its value may be constant even when the pointee is mutable.
func (e *evaluator) evaluateLoops(p *Program) bool {
	folded, _ := p.FoldConstants()
	args := folded.commonArguments(true)
	changed := false
	for j := range p.Funcs {
		f := &p.Funcs[j]
		if f.Name == "main" || f.Recursion != nil || len(f.Objects) > 0 {
			continue
		}
		loop := false
		for pc, i := range f.Code {
			if (i.Op == OpJmp || i.Op == OpJz) && i.Target <= pc {
				loop = true
			}
		}
		if loop && e.traceLoop(f, args[f.Name]) {
			changed = true
		}
	}
	return changed
}

func (e *evaluator) traceLoop(f *Func, args []argument) bool {
	path := evalPath{evaluator: e, f: f, mode: expandLoop, args: make([]evalValue, len(args)), mem: evalMemory{}}
	for j, a := range args {
		if a.seen && !a.variable {
			path.args[j] = number(a.value)
		}
	}
	if e.result.Listing {
		path.visits = make([]int, len(f.Code))
	}
	if _, ok := path.run(); !ok {
		return false
	}
	code, temps := path.code, path.temps
	drop := make([]bool, len(code))
	if !e.eliminatePlan(f.Name, code, nil, drop, len(temps), nil) {
		return false
	}
	out := code[:0]
	for j, op := range code {
		if !drop[j] {
			out = append(out, op)
		}
	}
	if len(out) >= len(f.Code) {
		return false
	}
	g := *f
	g.Code = out
	g.Temps = temps
	g.Locals = slices.Clone(f.Locals)
	if g.trim() != nil {
		return false
	}
	if path.visits != nil {
		trace := LoopTrace{Function: f.Name}
		for _, arg := range f.Arguments {
			if arg.Base != "" || arg.Name == "" {
				continue
			}
			if arg.Constant {
				trace.Arguments = append(trace.Arguments, arg.Name+" = "+strconv.FormatUint(arg.Value, 10))
			} else if arg.Slot >= 0 && arg.Slot < len(path.args) && path.args[arg.Slot].known {
				trace.Arguments = append(trace.Arguments, arg.Name+" = "+strconv.FormatUint(path.args[arg.Slot].bits, 10))
			}
		}
		// A single unconditional latch counts completed iterations. More
		// complex shapes still have a trace, but no simple trip count.
		head := -1
		for pc, i := range f.Code {
			if (i.Op == OpJmp || i.Op == OpJz) && i.Target <= pc {
				if head >= 0 || i.Op != OpJmp {
					head = -1
					trace.Iterations = 0
					break
				}
				head = i.Target
				trace.Iterations = path.visits[pc]
			}
		}
		for pc := 0; pc < head; pc++ {
			i := f.Code[pc]
			if i.Op == OpJz && path.visits[pc] > 0 {
				trace.Guards = append(trace.Guards, i.Line)
			}
		}
		e.result.LoopTraces = append(slices.Clip(e.result.LoopTraces), trace)
	}
	*f = g
	return true
}
