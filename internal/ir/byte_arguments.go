package ir

import "slices"

// ByteArguments truncates incoming integers whose only reads immediately
// discard all but the low byte. Keep the conversion at the caller after
// evaluating every argument, including side effects of wider expressions.
func (p *Program) ByteArguments() *Program {
	private := p.PrivateScalars()
	type input struct {
		name  string
		index int
	}
	slots := map[input]string{}
	for _, f := range p.Funcs {
		if f.Recursion != nil || len(f.Params) == 0 {
			continue
		}
		reads := make([]int, len(f.Params))
		uses := make([]int, len(f.Temps))
		for pc := range f.Code {
			i := &f.Code[pc]
			if i.Op == OpParam {
				reads[i.Value]++
			}
			i.operands(func(x *int) { uses[*x]++ })
		}
		stores := map[string]int{}
		for pc, i := range f.Code {
			switch i.Op {
			case OpStore:
				stores[i.Name]++
				if i.Volatile || i.Atomic != nil {
					delete(private, i.Name)
				}
			case OpLoad:
				if i.Volatile || i.Atomic != nil || uses[i.Dst] != 1 || pc+1 == len(f.Code) {
					delete(private, i.Name)
					continue
				}
				next := f.Code[pc+1]
				if next.Op != OpConv || next.X != i.Dst || !f.Temps[next.Dst].IsByte() {
					delete(private, i.Name)
				}
			}
		}
		for pc, i := range f.Code {
			if i.Op != OpParam || reads[i.Value] != 1 || pc+1 == len(f.Code) || uses[i.Dst] != 1 {
				continue
			}
			t := f.Params[i.Value]
			if t.IsByte() || t.real() {
				continue
			}
			dst := f.Code[pc+1]
			if dst.Op == OpStore && dst.X == i.Dst && stores[dst.Name] == 1 && private[dst.Name] == f.Name {
				slots[input{f.Name, int(i.Value)}] = dst.Name
			}
		}
	}
	if len(slots) == 0 {
		return p
	}
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	for j := range q.Funcs {
		f := &q.Funcs[j]
		f.Params = slices.Clone(f.Params)
		f.Locals = slices.Clone(f.Locals)
		f.Temps = slices.Clone(f.Temps)
		f.Code = slices.Clone(f.Code)
		narrow := map[string]bool{}
		for k := range f.Params {
			if name := slots[input{f.Name, k}]; name != "" {
				f.Params[k] = Byte
				narrow[name] = true
			}
		}
		for k, l := range f.Locals {
			if narrow[l.Name] {
				f.Locals[k].Type = Byte
			}
		}
		var extra map[int][]Inst
		for pc, i := range f.Code {
			switch i.Op {
			case OpParam:
				f.Temps[i.Dst] = f.Params[i.Value]
			case OpLoad:
				if narrow[i.Name] {
					f.Temps[i.Dst] = Byte
				}
			case OpCall:
				for k, id := range i.Args {
					if slots[input{i.Name, k}] == "" {
						continue
					}
					if extra == nil {
						extra = map[int][]Inst{}
					}
					if len(extra[pc]) == 0 {
						f.Code[pc].Args = slices.Clone(i.Args)
					}
					dst := len(f.Temps)
					f.Temps = append(f.Temps, Byte)
					extra[pc] = append(extra[pc], Inst{Op: OpConv, Dst: dst, X: id, Line: i.Line, Origin: i.Origin})
					f.Code[pc].Args[k] = dst
				}
			}
		}
		if extra != nil {
			g, ok := q.rebuild(f, f.Code, extra, make([]bool, len(f.Code)), f.Temps)
			if !ok {
				return p
			}
			*f = g
		}
	}
	if q.Verify() != nil {
		return p
	}
	return &q
}
