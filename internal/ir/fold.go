package ir

import "slices"

// FoldConstants returns a separate code variant with literal subexpressions
// evaluated in target types, plus the original-to-folded main PC mapping.
func (p *Program) FoldConstants() (*Program, []int) {
	return p.fold(nil)
}

// SimplifyArithmetic folds literals and integer identities together so
// a cancellation can expose a constant divisor in the same pass.
func (p *Program) SimplifyArithmetic() (*Program, []int) {
	var simplified bool
	q, pcs := p.fold(&simplified)
	if !simplified {
		return p, nil
	}
	return q, pcs
}

func (p *Program) fold(identities *bool) (*Program, []int) {
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	changed := false
	var pcs []int
	volatile := p.volatileNames()
	for k := range q.Funcs {
		f := &q.Funcs[k]
		if mapping := foldFunction(f, volatile, identities); mapping != nil {
			changed = true
			if f.Name == "main" {
				pcs = mapping
			}
		}
	}
	if !changed {
		return p, nil
	}
	return &q, pcs
}

func (p *Program) volatileNames() map[string]bool {
	volatile := make(map[string]bool)
	for _, g := range p.Globals {
		if g.Volatile {
			volatile[g.Name] = true
		}
	}
	for _, f := range p.Funcs {
		for _, v := range f.Locals {
			if v.Volatile {
				volatile[v.Name] = true
			}
		}
	}
	return volatile
}

func foldFunction(f *Func, volatile map[string]bool, identities *bool) []int {
	known := make([]bool, len(f.Temps))
	vals := make([]int64, len(f.Temps))
	// Most functions are unchanged. Keep their input slices shared
	// until a rewrite needs private instructions.
	code := f.Code
	changed := false
	edit := func() {
		if !changed {
			code = slices.Clone(code)
			changed = true
		}
	}
	// Aliases are local to the defining basic block, like the temporaries
	// they replace. Never rewrite a shared call or asm argument slice.
	aliases := map[int]int{}
	negate := map[int]bool{}
	def := make([]int, len(f.Temps))
	drop := make([]bool, len(code))
	var targets map[int]bool
	if identities != nil {
		targets = map[int]bool{}
		for _, i := range code {
			if i.Op == OpJmp || i.Op == OpJz {
				targets[i.Target] = true
			}
		}
	}
	for pc := range code {
		if len(aliases) > 0 {
			i := &code[pc]
			if len(i.Args) > 0 {
				i.Args = slices.Clone(i.Args)
			}
			i.operands(func(id *int) {
				if x, ok := aliases[*id]; ok {
					*id = x
				}
			})
		}
		i := code[pc]
		if i.definesTemp() {
			def[i.Dst] = pc
		}
		switch i.Op {
		case OpJz:
			// After folding a short-circuit operand, both edges can
			// reach the same instruction. Forward jumps are threaded
			// by trimMapped, including the jump on the fallthrough path.
			next := code[pc+1]
			if i.Target == pc+1 || next.Op == OpJmp && next.Target == i.Target {
				edit()
				drop[pc] = true
			}
			continue
		case OpStore:
			if identities != nil && !volatile[i.Name] && forwardsRemainder(f, pc, targets) {
				edit()
				aliases[code[pc+1].Dst] = i.X
				drop[pc] = true
				*identities = true
			}
			continue
		case OpConst:
		case OpConv:
			if !known[i.X] {
				continue
			}
		case OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpLt, OpGt, OpLe, OpGe, OpEq, OpNe:
			if !known[i.X] || !known[i.Y] {
				t := f.Temps[i.Dst]
				if identities == nil || t.real() {
					continue
				}
				x, y := i.X, i.Y
				if i.Op == OpMul && known[x] {
					x, y = y, x
				}
				switch {
				case (i.Op == OpDiv || i.Op == OpMul) && known[y] && vals[y] == 1:
					edit()
					aliases[i.Dst] = x
				case i.Op == OpMul && known[y] && uint64(vals[y])&t.mask() == t.mask():
					// Negation is subtraction in the promoted type. The
					// all-ones multiplier works for unsigned types too.
					edit()
					negate[pc] = true
					code[pc].Op, code[pc].Y = OpSub, x
				case i.Op == OpMod && known[y] && vals[y] == 1,
					(i.Op == OpSub || i.Op == OpXor) && sameInteger(code, f.Temps, def, x, y, volatile):
					edit()
					code[pc] = Inst{Op: OpConst, Dst: i.Dst, Line: i.Line, Origin: i.Origin, Optimization: i.Optimization}
					known[i.Dst] = true
				default:
					continue
				}
				*identities = true
				continue
			}
		default:
			continue
		}
		t := f.Temps[i.Dst]
		var x, y int64
		if i.Op != OpConst {
			x = vals[i.X]
		}
		if i.Op != OpConst && i.Op != OpConv {
			y = vals[i.Y]
		}
		v, msg := constantValue(i, f.Temps, x, y, false)
		if msg != "" {
			continue
		}
		known[i.Dst], vals[i.Dst] = true, v
		if i.Op != OpConst {
			edit()
			code[pc] = Inst{Op: OpConst, Dst: i.Dst, Value: uint64(v) & (1<<(8*scalarSize(t)) - 1), Line: i.Line, Origin: i.Origin, Optimization: i.Optimization}
		}
	}
	if !changed {
		return nil
	}
	used := make([]bool, len(f.Temps))
	for pc := len(code) - 1; pc >= 0; pc-- {
		if drop[pc] {
			continue
		}
		i := code[pc]
		if i.definesTemp() {
			_, alias := aliases[i.Dst]
			discardable := i.pureComputation() ||
				i.Op == OpLoad && !volatile[i.Name] && !i.Volatile && i.Atomic == nil
			if alias || !used[i.Dst] && discardable {
				drop[pc] = true
				continue
			}
		}
		if negate[pc] {
			used[i.Y] = true
			continue
		}
		code[pc].operands(func(x *int) { used[*x] = true })
	}
	if len(negate) == 0 {
		return f.filterCode(code, func(pc int, _ Inst) bool { return !drop[pc] })
	}
	f.Temps = slices.Clone(f.Temps)
	f.Code = make([]Inst, 0, len(code)+len(negate))
	mapping := make([]int, len(code))
	for pc, i := range code {
		mapping[pc] = len(f.Code)
		if drop[pc] {
			continue
		}
		if negate[pc] {
			i.X = len(f.Temps)
			f.Temps = append(f.Temps, f.Temps[i.Dst])
			f.Code = append(f.Code, Inst{Op: OpConst, Dst: i.X, Line: i.Line, Origin: i.Origin, Optimization: i.Optimization})
		}
		f.Code = append(f.Code, i)
	}
	f.redirectBranches(mapping)
	return mapping
}

// Equal promotions of adjacent reads observe the same value only for
// ordinary scalars. No store, call or indirect write may intervene.
func sameInteger(code []Inst, temps []Type, def []int, x, y int, volatile map[string]bool) bool {
	for code[def[x]].Op == OpConv && code[def[y]].Op == OpConv {
		x, y = code[def[x]].X, code[def[y]].X
		if temps[x] != temps[y] {
			return false
		}
	}
	if x == y {
		return true
	}
	a, b := code[def[x]], code[def[y]]
	if a.Op == OpParam && b.Op == OpParam {
		return a.Value == b.Value
	}
	if a.Op != OpLoad || b.Op != OpLoad || a.Name != b.Name || volatile[a.Name] || a.Atomic != nil || b.Atomic != nil {
		return false
	}
	for pc := min(def[x], def[y]) + 1; pc < max(def[x], def[y]); pc++ {
		if code[pc].Op != OpConv {
			return false
		}
	}
	return true
}

// Compact code in place and redirect branches to the next retained instruction.
func (f *Func) filterCode(code []Inst, keep func(int, Inst) bool) []int {
	mapping := make([]int, len(code))
	f.Code = code[:0]
	for pc, i := range code {
		mapping[pc] = len(f.Code)
		if keep(pc, i) {
			f.Code = append(f.Code, i)
		}
	}
	f.redirectBranches(mapping)
	return mapping
}

func (f *Func) redirectBranches(mapping []int) {
	for k, i := range f.Code {
		if i.Op == OpJmp || i.Op == OpJz {
			f.Code[k].Target = mapping[i.Target]
		}
	}
}

// In ++v; v %= N, keep the incremented value in its converted type
// until the remainder store. Then every loop iteration stores a value
// below N, a bound that applies even at the loop header.
func forwardsRemainder(f *Func, pc int, targets map[int]bool) bool {
	if pc+1 >= len(f.Code) {
		return false
	}
	store, load := f.Code[pc], f.Code[pc+1]
	if store.Atomic != nil || load.Op != OpLoad || load.Name != store.Name || load.Atomic != nil ||
		targets[pc+1] || f.Temps[store.X] != f.Temps[load.Dst] {
		return false
	}
	id := load.Dst
	mod := false
	for j := pc + 2; j < len(f.Code) && !targets[j]; j++ {
		i := f.Code[j]
		switch i.Op {
		case OpConst:
			continue
		case OpConv, OpMod:
			if i.X != id {
				return false
			}
			mod = mod || i.Op == OpMod
			id = i.Dst
		case OpStore:
			return mod && i.Name == store.Name && i.X == id && i.Atomic == nil
		default:
			return false
		}
	}
	return false
}
