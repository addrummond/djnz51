package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// A va_arg reads a compiler-owned pack. Resolve the cursor separately
// from the pointer fetched from it: different fields of the same pack
// may hold addresses in different spaces, even in a shared thread body.
func variadicSpaces(p *ir.Program, m Map, addressed map[string]bool, sites map[string]map[int]pointerSource) {
	type site struct {
		fn *ir.Func
		pc int
	}
	type field struct {
		base   string
		offset int
	}
	packs := map[string]bool{}
	add := func(objects []ir.Object) {
		for _, o := range objects {
			if o.Variadic {
				packs[o.Members[0]] = true
			}
		}
	}
	add(p.Objects)
	for _, f := range p.Funcs {
		add(f.Objects)
	}
	if len(packs) == 0 {
		return
	}
	globalParts := localParts(ir.Func{Locals: p.Globals, Objects: p.Objects})
	space := func(name string) spaceMask {
		if loc, ok := m.Locations[name]; ok {
			switch loc.Space {
			case place.DATA, place.IDATA:
				return internalSpace
			case place.XDATA:
				return externalSpace
			}
		}
		return codeSpace
	}
	// Any va_list can be copied. Bound its possible locations by the
	// union of pack placements, including locals lifted into shared RAM.
	var cursors spaceMask
	for base := range packs {
		if _, ok := m.Locations[base]; !ok {
			return
		}
		cursors |= space(base)
	}
	// Resolve a field only if every assignment stores a direct address.
	fields := map[field]spaceMask{}
	callers := map[string][]site{}
	defs := map[*ir.Func][]int{}
	stores := map[*ir.Func]*ir.ScalarStores{}
	private := map[string]bool{}
	for j := range p.Funcs {
		f := &p.Funcs[j]
		if f.Recursion != nil {
			return
		}
		for _, l := range f.Locals {
			if !l.Volatile && !addressed[l.Name] {
				private[l.Name] = true
			}
		}
		for _, o := range f.Objects {
			for _, name := range o.Members {
				delete(private, name)
			}
		}
		def := f.TempDefinitions()
		defs[f] = def
		parts := localParts(*f)
		for pc, i := range f.Code {
			switch i.Op {
			case ir.OpAsm:
				delete(private, i.Name)
			case ir.OpCall:
				callers[i.Name] = append(callers[i.Name], site{f, pc})
			case ir.OpStore:
				part, ok := parts[i.Name]
				if !ok {
					part = globalParts[i.Name]
				}
				if packs[part.first] {
					key := field{part.first, part.offset}
					v := f.Code[def[i.X]]
					if v.Op == ir.OpAddr && !v.IntToPtr {
						fields[key] |= space(v.Name)
					} else {
						fields[key] = anySpace
					}
				}
			}
		}
	}
	// Walk backwards from each string/array access through copies and
	// constant cursor advances. Stop at unsupported definitions or budget
	// exhaustion. Offset -1 means we are still following the loaded value.
	budget := 50000
	var trace func(*ir.Func, int, int, int) spaceMask
	trace = func(f *ir.Func, id, off, depth int) spaceMask {
		budget--
		if budget < 0 || depth > 64 || off > 255 || f.Temps[id] != pointerType(p) {
			return anySpace
		}
		pc := defs[f][id]
		i := f.Code[pc]
		switch i.Op {
		case ir.OpAddr:
			if off >= 0 && packs[i.Name] {
				x := f.Code[defs[f][i.X]]
				if x.Op == ir.OpConst && x.Value == 0 {
					if mask := fields[field{i.Name, off}]; mask != 0 {
						return mask
					}
				}
			}
		case ir.OpParam:
			var mask spaceMask
			for _, s := range callers[f.Name] {
				mask |= trace(s.fn, s.fn.Code[s.pc].Args[i.Value], off, depth+1)
				if mask == anySpace {
					break
				}
			}
			if mask != 0 {
				return mask
			}
		case ir.OpIndLoad:
			if off < 0 && i.VAArg {
				return trace(f, i.X, 0, depth+1)
			}
		case ir.OpAdd:
			if off >= 0 {
				step := f.Code[defs[f][i.Y]]
				if step.Op != ir.OpConst || step.Value > 255 {
					return anySpace
				}
				off += int(step.Value)
			}
			return trace(f, i.X, off, depth+1)
		case ir.OpLoad:
			if !private[i.Name] || i.Volatile || i.Atomic != nil {
				return anySpace
			}
			if stores[f] == nil {
				stores[f] = f.ScalarStores()
			}
			var mask spaceMask
			// Finish the walk before tracing a store, which can reuse its scratch.
			var reaching []int
			if stores[f].Reaching(pc, func(k int) { reaching = append(reaching, k) }) {
				for _, k := range reaching {
					mask |= trace(f, f.Code[k].X, off, depth+1)
					if mask == anySpace {
						break
					}
				}
				if mask != 0 {
					return mask
				}
			}
		}
		return anySpace
	}
	for j := range p.Funcs {
		f := &p.Funcs[j]
		for pc, i := range f.Code {
			if i.Op != ir.OpIndLoad || i.Name != "" {
				continue
			}
			mask := cursors
			if !i.VAArg {
				mask = trace(f, i.X, -1, 0)
			}
			if mask != anySpace {
				sites[f.Name][pc] = pointerSource{space: mask}
			}
		}
	}
}
