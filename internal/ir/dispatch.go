package ir

import (
	"fmt"
	"slices"
)

// A run of equality branches over a saved selector has a common miss
// edge. Subtract the smallest case in unsigned arithmetic, check the
// high byte once and dispatch on the low byte. This also exposes dense
// ranges with a nonzero base to the backend's zero-based jump tables.
func (p *Program) narrowDispatch() *Program {
	private := p.PrivateScalars()
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	changed := false
	for j, f := range p.Funcs {
		targets := make([]bool, len(f.Code))
		for _, i := range f.Code {
			if i.Op == OpJmp || i.Op == OpJz {
				targets[i.Target] = true
			}
		}
		var code []Inst
		extra := map[int][]Inst{}
		for pc := 0; pc+4*MinTableCases <= len(f.Code); pc++ {
			first := f.Code[pc]
			if first.Op != OpLoad || private[first.Name] != f.Name {
				continue
			}
			typ := f.Temps[first.Dst]
			if typ != Int && typ != Uint {
				continue
			}
			end := pc
			lo, hi := uint64(65535), uint64(0)
			for end+4 < len(f.Code) {
				load, lit, test, jump := f.Code[end], f.Code[end+1], f.Code[end+2], f.Code[end+3]
				if end != pc && targets[end] || targets[end+1] || targets[end+2] || targets[end+3] ||
					load.Op != OpLoad || load.Name != first.Name || load.Atomic != nil || load.Volatile ||
					lit.Op != OpConst || lit.DepthLimit || lit.IntToPtr || test.Op != OpNe || test.X != load.Dst || test.Y != lit.Dst ||
					jump.Op != OpJz || jump.X != test.Dst {
					break
				}
				if max(hi, lit.Value)-min(lo, lit.Value) > 255 {
					break
				}
				lo, hi = min(lo, lit.Value), max(hi, lit.Value)
				end += 4
			}
			if end-pc < 4*MinTableCases {
				continue
			}
			if code == nil {
				code = slices.Clone(f.Code)
				f.Temps = slices.Clone(f.Temps)
				f.Locals = slices.Clone(f.Locals)
			}
			slot := fmt.Sprintf("@%s.dispatch.%d", f.Name, pc)
			f.Locals = append(f.Locals, Global{Name: slot, Type: Byte})
			// Save the low byte before branching. No temporary crosses the guard.
			emit := func(op Operation, t Type, x, y int, value uint64) int {
				dst := len(f.Temps)
				f.Temps = append(f.Temps, t)
				extra[pc] = append(extra[pc], Inst{Op: op, Dst: dst, X: x, Y: y, Value: value, Line: first.Line, Origin: first.Origin})
				return dst
			}
			x := emit(OpLoad, typ, 0, 0, 0)
			extra[pc][0].Name = first.Name
			if typ != Uint {
				x = emit(OpConv, Uint, x, 0, 0)
			}
			if lo != 0 {
				x = emit(OpSub, Uint, x, emit(OpConst, Uint, 0, 0, lo), 0)
			}
			low := emit(OpConv, Byte, x, 0, 0)
			extra[pc] = append(extra[pc], Inst{Op: OpStore, Name: slot, X: low, Line: first.Line, Origin: first.Origin})
			fits := emit(OpLt, Int, x, emit(OpConst, Uint, 0, 0, 256), 0)
			extra[pc] = append(extra[pc], Inst{Op: OpJz, X: fits, Target: end, Line: first.Line, Origin: first.Origin})
			for k := pc; k < end; k += 4 {
				code[k].Name = slot
				f.Temps[code[k].Dst] = Byte
				code[k+1].Value -= lo
				cmp := &code[k+2]
				extra[k+2] = []Inst{{Op: OpConv, Dst: len(f.Temps), X: cmp.X, Line: cmp.Line, Origin: cmp.Origin}}
				cmp.X = len(f.Temps)
				f.Temps = append(f.Temps, typ)
			}
			pc = end - 1
		}
		if code != nil {
			g, ok := q.rebuild(&f, code, extra, make([]bool, len(code)), f.Temps)
			if !ok {
				return p
			}
			q.Funcs[j] = g
			changed = true
		}
	}
	if !changed {
		return p
	}
	return &q
}
