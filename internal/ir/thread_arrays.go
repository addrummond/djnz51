package ir

import (
	"slices"
	"strings"
)

// ThreadArrayArguments lets copies of a function use the same instructions
// even when each thread indexes a different byte array. Pass its address
// from the caller, leaving the array in permanent per-slot storage.
func (p *Program) ThreadArrayArguments() *Program {
	if len(p.tls) == 0 {
		return p
	}
	tls := map[string]bool{}
	for _, names := range p.tls {
		for src, dst := range names {
			tls[src] = true
			tls[dst] = true
		}
	}
	arrays := map[string]bool{}
	for _, o := range p.Objects {
		if o.Array && len(o.RecordTypes) == 0 && o.Size <= 256 && len(o.Members) == 1 && tls[o.Members[0]] {
			arrays[o.Members[0]] = true
		}
	}
	bases := map[string]string{}
	counts := map[string]int{}
	for _, f := range p.Funcs {
		if f.Recursion != nil || f.HasHotAttribute() || len(f.Params) >= MaxParams {
			continue
		}
		name := ""
		for _, i := range f.Code {
			if i.Op == OpAddr || i.Region != nil {
				name = ""
				break
			}
			if !arrays[i.Name] || (i.Op != OpALoad && i.Op != OpAStore) {
				continue
			}
			id := i.Dst
			if i.Op == OpAStore {
				id = i.X
			}
			if name != "" && i.Name != name || !f.Temps[id].IsByte() || i.Volatile || i.Atomic != nil || i.WideIndex {
				name = ""
				break
			}
			name = i.Name
		}
		if name != "" {
			base, _, _ := strings.Cut(f.Name, ".irq")
			counts[base]++
			bases[f.Name] = name
		}
	}
	for name := range bases {
		base, _, _ := strings.Cut(name, ".irq")
		if counts[base] < 2 {
			delete(bases, name)
		}
	}
	if len(bases) == 0 {
		return p
	}
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	q.MainMapping = nil
	ptr := p.pointerType()
	for j, f := range p.Funcs {
		base := bases[f.Name]
		index := len(f.Params)
		if base != "" {
			f.Params = append(slices.Clip(f.Params), ptr)
			f.Arguments = append(slices.Clip(f.Arguments), Argument{Name: "@array", Slot: index, FullPointer: true})
		}
		code := slices.Clone(f.Code)
		extra := map[int][]Inst{}
		f.Temps = slices.Clip(f.Temps)
		for pc, i := range code {
			id := len(f.Temps)
			if i.Op == OpCall && bases[i.Name] != "" {
				f.Temps = append(f.Temps, Byte, ptr)
				extra[pc] = []Inst{
					{Op: OpConst, Dst: id, Line: i.Line, Origin: i.Origin},
					{Op: OpAddr, Name: bases[i.Name], X: id, Dst: id + 1, Line: i.Line, Origin: i.Origin},
				}
				code[pc].Args = append(slices.Clip(i.Args), id+1)
			}
			if base == "" || i.Name != base || (i.Op != OpALoad && i.Op != OpAStore) {
				continue
			}
			sub := i.X
			if i.Op == OpAStore {
				sub = i.Y
				code[pc].Op, code[pc].Y, code[pc].Dst = OpIndStore, id+2, -1
			} else {
				code[pc].Op, code[pc].X = OpIndLoad, id+2
			}
			code[pc].Name = ""
			f.Temps = append(f.Temps, ptr, ptr, ptr)
			extra[pc] = []Inst{
				{Op: OpParam, Value: uint64(index), Dst: id, Line: i.Line, Origin: i.Origin},
				{Op: OpConv, X: sub, Dst: id + 1, Line: i.Line, Origin: i.Origin},
				{Op: OpAdd, X: id, Y: id + 1, Dst: id + 2, Line: i.Line, Origin: i.Origin},
			}
		}
		if len(extra) == 0 {
			continue
		}
		g, ok := q.rebuild(&f, code, extra, make([]bool, len(code)), f.Temps)
		if !ok {
			return p
		}
		q.Funcs[j] = g
	}
	if q.Verify() != nil {
		return p
	}
	return &q
}
