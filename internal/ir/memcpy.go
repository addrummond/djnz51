package ir

import (
	"fmt"
	"slices"
	"strings"
)

// ExpandMemcpy exposes constant-sized copies between named byte arrays
// to the ordinary loop selector. The caller compares the linked image
// against the one retaining the library routine.
func (p *Program) ExpandMemcpy() (*Program, []int) {
	var library []string
	for _, f := range p.Funcs {
		if f.File != "<djnz51/string.h>" || !f.Inline {
			continue
		}
		if (f.Name == "memcpy" || strings.HasSuffix(f.Name, ".memcpy")) && len(f.Params) == 3 && f.Ret == p.pointerType() {
			library = append(library, f.Name)
		}
	}
	if len(library) == 0 {
		return p, nil
	}
	sizes := map[string]int{}
	for _, o := range p.Objects {
		if o.Array && len(o.RecordTypes) == 0 {
			sizes[o.Name] = o.Size
		}
	}
	for _, g := range p.Globals {
		if g.Type != Byte || g.Volatile {
			delete(sizes, g.Name)
		}
	}
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	q.Unused = slices.Clone(p.Unused)
	changed := false
	var main []int
	for j := range q.Funcs {
		f := &q.Funcs[j]
		if !slices.ContainsFunc(f.Code, func(i Inst) bool { return i.Op == OpCall && slices.Contains(library, i.Name) }) {
			continue
		}
		used := make([]bool, len(f.Temps))
		for pc := range f.Code {
			f.Code[pc].operands(func(id *int) { used[*id] = true })
		}
		f.Temps = slices.Clone(f.Temps)
		f.Locals = slices.Clone(f.Locals)
		mapping := make([]int, len(f.Code))
		code := make([]Inst, 0, len(f.Code))
		for pc, i := range f.Code {
			mapping[pc] = len(code)
			if i.Op != OpCall || pc < 5 || !slices.Contains(library, i.Name) || !copyArguments(f.Code[pc-5:pc], i, sizes) {
				code = append(code, i)
				continue
			}
			changed = true
			args := f.Code[pc-5 : pc]
			code = code[:len(code)-5]
			for k := pc - 5; k <= pc; k++ {
				mapping[k] = len(code)
			}
			code = f.appendCopy(code, i, args[1].Name, args[3].Name, args[4].Value)
			if used[i.Dst] {
				dst := args[1]
				dst.Dst = i.Dst
				code = append(code, args[0], dst)
			}
		}
		for pc, i := range f.Code {
			if i.Op == OpJz || i.Op == OpJmp {
				code[mapping[pc]].Target = mapping[i.Target]
			}
		}
		f.Code = code
		if f.Name == "main" {
			main = mapping
		}
	}
	// A live temporary spanning the call cannot cross the new back edge.
	if !changed || q.reachable(nil) != nil || q.Verify() != nil {
		return p, nil
	}
	return &q, main
}

// Match the folded argument sequence &dst[0], &src[0], length.
func copyArguments(args []Inst, call Inst, sizes map[string]int) bool {
	n := args[4]
	if len(call.Args) != 3 || n.Op != OpConst || n.Dst != call.Args[2] || n.Value < 2 || n.Value > maxCopyBytes {
		return false
	}
	for k := range 2 {
		z, a := args[2*k], args[2*k+1]
		if z.Op != OpConst || z.Value != 0 || a.Op != OpAddr || a.X != z.Dst || a.Dst != call.Args[k] || uint64(sizes[a.Name]) < n.Value {
			return false
		}
	}
	return true
}

func (f *Func) appendCopy(code []Inst, call Inst, dst, src string, n uint64) []Inst {
	name := fmt.Sprintf("@copy.%s.%d", f.Name, len(f.Locals))
	f.Locals = append(f.Locals, Global{Name: name, Type: Uint})
	emit := func(i Inst, t Type) int {
		i.Line, i.Origin, i.Region = call.Line, call.Origin, call.Region
		if t != Void {
			i.Dst = len(f.Temps)
			f.Temps = append(f.Temps, t)
		}
		code = append(code, i)
		return i.Dst
	}
	zero := emit(Inst{Op: OpConst}, Uint)
	emit(Inst{Op: OpStore, Name: name, X: zero}, Void)
	body := len(code)
	index := emit(Inst{Op: OpLoad, Name: name}, Uint)
	value := emit(Inst{Op: OpALoad, Name: src, X: index, WideIndex: n > 256}, Byte)
	emit(Inst{Op: OpAStore, Name: dst, X: value, Y: index, WideIndex: n > 256}, Void)
	old := emit(Inst{Op: OpLoad, Name: name}, Uint)
	one := emit(Inst{Op: OpConst, Value: 1}, Uint)
	next := emit(Inst{Op: OpAdd, X: old, Y: one}, Uint)
	emit(Inst{Op: OpStore, Name: name, X: next}, Void)
	pos := emit(Inst{Op: OpLoad, Name: name}, Uint)
	limit := emit(Inst{Op: OpConst, Value: n}, Uint)
	done := emit(Inst{Op: OpEq, X: pos, Y: limit}, Int)
	emit(Inst{Op: OpJz, X: done, Target: body}, Void)
	return code
}
