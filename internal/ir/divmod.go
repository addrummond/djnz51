package ir

import (
	"fmt"
	"slices"
)

// FuseDivMod makes both results available at the remainder expression.
// Only a private dividend can be updated early across a call or indirect
// store. Keep the consumer (and its side effects) in its original position.
func (p *Program) FuseDivMod() *Program {
	found := false
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			if i.Op == OpMod {
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		return p
	}
	folded, pcs := p.FoldConstants()
	q := *folded
	if pcs != nil {
		q.mapMain(pcs)
	}
	private := q.PrivateScalars()
	changed := false
	for j, f := range q.Funcs {
		if !slices.ContainsFunc(f.Code, func(i Inst) bool { return i.Op == OpMod }) {
			continue
		}
		targets := make([]bool, len(f.Code))
		uses := make([]int, len(f.Temps))
		for pc := range f.Code {
			i := &f.Code[pc]
			if i.Op == OpJmp || i.Op == OpJz {
				targets[i.Target] = true
			}
			i.operands(func(v *int) { uses[*v]++ })
		}
		var code []Inst
		extra := map[int][]Inst{}
		drop := make([]bool, len(f.Code))
		for pc := 0; pc+8 <= len(f.Code); pc++ {
			load, n, r, b := f.Code[pc], f.Code[pc+1], f.Code[pc+2], f.Code[pc+3]
			if load.Op != OpLoad || private[load.Name] != f.Name || n.Op != OpConst || n.Value < 2 || n.Value > 128 ||
				r.Op != OpMod || r.X != load.Dst || r.Y != n.Dst || b.Op != OpConv || b.X != r.Dst || f.Temps[b.Dst] != Byte {
				continue
			}
			switch f.Temps[load.Dst] {
			case Uint, Uint24, Ulong, UlongLong:
			default:
				continue
			}
			if uses[load.Dst] != 1 || uses[n.Dst] != 1 || uses[r.Dst] != 1 || targets[pc+1] || targets[pc+2] || targets[pc+3] || load.Volatile || load.Atomic != nil {
				continue
			}
			end := quotientUpdate(&f, pc+4, load.Name, n.Value, targets, uses)
			if end < 0 {
				continue
			}
			if code == nil {
				code = slices.Clone(f.Code)
				f.Temps = slices.Clone(f.Temps)
				f.Locals = slices.Clone(f.Locals)
			}
			slot := fmt.Sprintf("@%s.remainder.%d", f.Name, pc)
			f.Locals = append(f.Locals, Global{Name: slot, Type: Byte})
			save := b
			save.Dst = len(f.Temps)
			f.Temps = append(f.Temps, Byte)
			store := Inst{Op: OpStore, Name: slot, X: save.Dst, Line: b.Line, Origin: b.Origin, Region: b.Region}
			extra[pc+3] = append([]Inst{save, store}, code[end:end+4]...)
			code[pc+3] = Inst{Op: OpLoad, Name: slot, Dst: b.Dst, Line: b.Line, Origin: b.Origin, Region: b.Region}
			for k := end; k < end+4; k++ {
				drop[k] = true
			}
			pc = end + 3
		}
		if code != nil {
			g, ok := q.rebuild(&f, code, extra, drop, f.Temps)
			if !ok {
				return p
			}
			if !changed {
				q.Funcs = slices.Clone(q.Funcs)
				changed = true
			}
			q.Funcs[j] = g
		}
	}
	if !changed {
		return p
	}
	return &q
}

// Stop at the first intervening use of the dividend or block boundary.
// All operands of the moved assignment must be defined inside it.
func quotientUpdate(f *Func, start int, name string, divisor uint64, targets []bool, uses []int) int {
	for pc := start; pc+4 <= len(f.Code); pc++ {
		i := f.Code[pc]
		if targets[pc] || i.Atomic != nil {
			break
		}
		switch i.Op {
		case OpJmp, OpJz, OpRet, OpAsm:
			return -1
		}
		if i.Name != name {
			continue
		}
		n, q, s := f.Code[pc+1], f.Code[pc+2], f.Code[pc+3]
		if i.Op == OpLoad && !i.Volatile && n.Op == OpConst && n.Value == divisor && q.Op == OpDiv && q.X == i.Dst && q.Y == n.Dst &&
			s.Op == OpStore && s.Name == name && s.X == q.Dst && !s.Volatile && s.Atomic == nil &&
			!targets[pc+1] && !targets[pc+2] && !targets[pc+3] && uses[i.Dst] == 1 && uses[n.Dst] == 1 && uses[q.Dst] == 1 {
			return pc
		}
		break
	}
	return -1
}
