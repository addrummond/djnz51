package ir

import (
	"fmt"
	"slices"
	"strings"
)

// OptimizeLoopValues trades private storage for fewer computations. The
// caller compares linked images because the extra live ranges can spill.
func (p *Program) OptimizeLoopValues() *Program {
	casts := map[string]bool{}
	for _, f := range p.Funcs {
		if f.File == "<softfloat>" && strings.HasPrefix(f.Name, "__fp_cast_") {
			casts[f.Name] = true
		}
	}
	private := p.PrivateScalars()
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	changed := false
	for j, f := range p.Funcs {
		if f.Recursion != nil || f.HasHotAttribute() {
			continue
		}
		uses := make([]int, len(f.Temps))
		target := make([]bool, len(f.Code))
		candidate := false
		for pc := range f.Code {
			i := &f.Code[pc]
			if i.Op == OpJmp || i.Op == OpJz {
				target[i.Target] = true
				candidate = candidate || i.Target < pc
			}
			i.operands(func(id *int) { uses[*id]++ })
		}
		if !candidate {
			continue
		}
		code := slices.Clone(f.Code)
		drop := make([]bool, len(code))
		extra := map[int][]Inst{}
		f.Temps = slices.Clip(f.Temps)
		f.Locals = slices.Clip(f.Locals)
		for pc, i := range f.Code {
			if i.Op != OpJz && i.Op != OpJmp {
				continue
			}
			if i.Op == OpJz && pc >= 4 {
				test, conv, store, load := code[pc-4], code[pc-3], code[pc-2], code[pc-1]
				// flag = comparison; if (flag) ... . Set the false value
				// first, then test the comparison directly and write one
				// only on fallthrough. No other edge may enter the stores.
				if test.Op >= OpEq && test.Op <= OpGe && conv.Op == OpConv && conv.X == test.Dst &&
					store.Op == OpStore && store.X == conv.Dst && load.Op == OpLoad && load.Name == store.Name && i.X == load.Dst &&
					private[store.Name] == f.Name && !store.Volatile && !load.Volatile && store.Atomic == nil && load.Atomic == nil &&
					uses[test.Dst] == 1 && uses[conv.Dst] == 1 && uses[load.Dst] == 1 && f.Temps[conv.Dst].IsByte() &&
					!slices.Contains(target[pc-3:pc+1], true) {
					zero := len(f.Temps)
					f.Temps = append(f.Temps, f.Temps[conv.Dst])
					clear := store
					clear.X = zero
					extra[pc-4] = append(extra[pc-4], Inst{Op: OpConst, Dst: zero, Line: store.Line, Origin: store.Origin}, clear)
					i.X = test.Dst
					code[pc-3] = i
					code[pc-2] = Inst{Op: OpConst, Dst: conv.Dst, Value: 1, Line: conv.Line, Origin: conv.Origin}
					code[pc-1] = store
					drop[pc] = true
				}
			}
			if len(casts) == 0 || i.Target >= pc {
				continue
			}
			loop := analyzeLoop(f, pc)
			if loop == nil || loop.cycle || len(loop.values) < 2 {
				continue
			}
			// OpParam reads the immutable incoming value. Generated float
			// conversions are total and have no visible side effects.
			type key struct {
				name  string
				param uint64
			}
			saved := map[key]string{}
			for k := loop.body + 1; k < loop.latch; k++ {
				arg, call := code[k-1], code[k]
				if arg.Op != OpParam || call.Op != OpCall || !casts[call.Name] || len(call.Args) != 1 || call.Args[0] != arg.Dst || uses[arg.Dst] != 1 || call.Dst < 0 || target[k] || call.Region != nil {
					continue
				}
				id := key{call.Name, arg.Value}
				name := saved[id]
				if name == "" {
					name = fmt.Sprintf("@%s.invariant.%d", f.Name, k)
					saved[id] = name
					t := f.Temps[call.Dst]
					f.Locals = append(f.Locals, Global{Name: name, Type: t})
					init := call
					init.Dst = len(f.Temps)
					f.Temps = append(f.Temps, t)
					extra[loop.init] = append(extra[loop.init], arg, init, Inst{Op: OpStore, Name: name, X: init.Dst, Line: call.Line, Origin: call.Origin})
				}
				drop[k-1] = true
				code[k] = Inst{Op: OpLoad, Name: name, Dst: call.Dst, Line: call.Line, Origin: call.Origin}
			}
		}
		if len(extra) == 0 {
			continue
		}
		g, ok := q.rebuild(&f, code, extra, drop, f.Temps)
		if !ok {
			return p
		}
		q.Funcs[j] = g
		changed = true
	}
	if !changed || q.Verify() != nil {
		return p
	}
	return &q
}
