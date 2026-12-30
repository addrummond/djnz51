package mcs51

import (
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func pointerType(p *ir.Program) ir.Type {
	if p.FarPointers {
		return ir.Uint24
	}
	return ir.Uint
}

// A compact slot stores the address within a known RAM space, or an
// offset into one CODE table. A fixed base with zero offset needs no slot.
type compactPointer struct {
	bases                  []string
	storage                ir.Type
	fixed, table, needsRAM bool
}

func ramPage(space place.Space) int {
	switch space {
	case place.DATA, place.IDATA:
		return internalPage
	case place.XDATA:
		return externalPage
	}
	return 0
}

// A byte slot omits DPH only if every possible object lies within
// the same page. Require the whole allocation, since member addresses
// may also be used to access their enclosing object.
func (c *compactPointer) onePage(m Map) bool {
	page := m.Locations[c.bases[0]].Address >> 8
	for _, name := range c.bases {
		loc, ok := m.Placement.Locations[name]
		n := m.StorageBytes[name]
		if !ok || n <= 0 || loc.Address>>8 != page || (loc.Address+n-1)>>8 != page {
			return false
		}
	}
	return true
}

// Recheck the actual placement after shrinking the slots. DATA and
// IDATA use the same indirect addressing mode, even across 0x80.
func (c *compactPointer) valid(m Map) bool {
	if len(c.bases) == 0 {
		return false
	}
	if c.table {
		return len(c.bases) == 1 && !c.needsRAM
	}
	page := ramPage(m.Locations[c.bases[0]].Space)
	if page == 0 || page == externalPage && !c.fixed && c.storage == ir.Byte && m.Placement.ExternalEnd > 256 && !c.onePage(m) {
		return false
	}
	for _, base := range c.bases[1:] {
		if ramPage(m.Locations[base].Space) != page {
			return false
		}
	}
	return true
}

// Follow the operand carrying each address. Only dereferences, displacement
// arithmetic and writeback to the same slot may discard the high byte.
// In particular comparisons (including null tests), calls and escaping
// addresses must retain the ordinary pointer representation.
func compactSlots(p *ir.Program, m Map, fixed map[string]string) map[string]*compactPointer {
	slots := map[string]*compactPointer{}
	add := func(vars []ir.Global, objects []ir.Object) {
		for _, v := range vars {
			if v.Type == pointerType(p) && (!v.Volatile || p.ImplicitVolatile[v.Name]) && p.Initial[v.Name] == nil {
				slots[v.Name] = &compactPointer{storage: ir.Byte, fixed: !v.Volatile && fixed[v.Name] == "" && p.RAMRegions[v.Name] == ""}
			}
		}
		for _, o := range objects {
			for _, name := range o.Members {
				delete(slots, name)
			}
		}
	}
	add(p.Globals, p.Objects)
	for _, f := range p.Funcs {
		add(f.Locals, f.Objects)
	}
	for name := range addressedObjects(p) {
		delete(slots, name)
	}
	tables := map[string]int{}
	for _, t := range p.Tables {
		tables[t.Name] = len(t.Data)
	}
	for _, f := range p.Funcs {
		defs := make([]*ir.Inst, len(f.Temps))
		from := make([]string, len(f.Temps))
		for pc, i := range f.Code {
			if i.Op == ir.OpAddr || i.Op == ir.OpConst {
				defs[i.Dst] = &f.Code[pc]
			}
			operands(i, func(id int) {
				name := from[id]
				c := slots[name]
				if c == nil {
					return
				}
				switch {
				case i.Op == ir.OpIndLoad:
					// CODE lookups support the same widths as RAM reads.
				case i.Op == ir.OpIndStore && id != i.X:
					c.needsRAM = true
				case (i.Op == ir.OpAdd || i.Op == ir.OpSub) && id != i.Y:
					// A byte displacement preserves the base for a valid dereference.
				case i.Op == ir.OpStore && i.Name == name:
					c.fixed = false
				default:
					delete(slots, name)
				}
			})
			switch i.Op {
			case ir.OpLoad:
				from[i.Dst] = i.Name
			case ir.OpAdd, ir.OpSub:
				from[i.Dst] = from[i.X]
				// Adding a displacement preserves the address space.
				// Keep the arithmetic, even if the initial base was fixed.
				if def := defs[i.X]; def != nil && def.Op == ir.OpAddr && (m.Locations[def.Name].Space != place.Unspecified || p.FarPointers && tables[def.Name] > 256) {
					defs[i.Dst] = def
				}
			case ir.OpStore:
				c := slots[i.Name]
				if c == nil {
					continue
				}
				x := defs[i.X]
				if x != nil && x.Op == ir.OpAddr {
					base := x.Name
					if !slices.Contains(c.bases, base) {
						c.bases = append(c.bases, base)
					}
					if size, ok := tables[base]; ok {
						if size > 256 {
							if !p.FarPointers {
								delete(slots, i.Name)
								continue
							}
							c.storage = ir.Uint
						}
						c.table = true
					}
					offset := defs[x.X]
					c.fixed = c.fixed && x.Dst == i.X && len(c.bases) == 1 && offset != nil && offset.Op == ir.OpConst && offset.Value == 0
				} else if from[i.X] != i.Name {
					delete(slots, i.Name)
				}
			}
		}
	}
	for name, c := range slots {
		if p.FarPointers && !c.table && len(c.bases) > 0 && m.Locations[c.bases[0]].Space == place.XDATA && m.Placement.ExternalEnd > 256 && !c.onePage(m) {
			c.storage = ir.Uint
		}
		if !c.valid(m) {
			delete(slots, name)
		}
	}
	return slots
}

// Keep pointer expressions at their C width. Truncate only at stores and
// widen at loads so byteDemand can drop the unused high lanes. Rebuild the
// original main PC mapping for source listings and simulator breakpoints.
func compactStorage(p *ir.Program, slots map[string]*compactPointer) (*ir.Program, []int) {
	narrow := func(vars []ir.Global) []ir.Global {
		out := make([]ir.Global, 0, len(vars))
		for _, v := range vars {
			if c := slots[v.Name]; c != nil {
				if c.fixed {
					continue
				}
				v.Type = c.storage
			}
			out = append(out, v)
		}
		return out
	}
	q := *p
	q.Globals = narrow(p.Globals)
	q.Funcs = slices.Clone(p.Funcs)
	var mainPC []int
	for j := range q.Funcs {
		f := &q.Funcs[j]
		f.Locals = narrow(f.Locals)
		mapping := rewritePointers(f, slots)
		if f.Name == "main" {
			mainPC = mapping
		}
	}
	return &q, mainPC
}

func rewritePointers(f *ir.Func, slots map[string]*compactPointer) []int {
	if !slices.ContainsFunc(f.Code, func(i ir.Inst) bool { return (i.Op == ir.OpLoad || i.Op == ir.OpStore) && slots[i.Name] != nil }) {
		return nil
	}
	code := f.Code
	f.Code = make([]ir.Inst, 0, len(code))
	f.Temps = slices.Clone(f.Temps)
	mapping := make([]int, len(code))
	from := make([]*compactPointer, len(f.Temps))
	defs := make([]*ir.Inst, len(f.Temps))
	// A fixed pointer has no store. CODE pointers store the original
	// offset directly. Drop address materialization only if no use remains.
	uses := make([]int, len(f.Temps))
	for pc, i := range code {
		if i.Op == ir.OpAddr {
			defs[i.Dst] = &code[pc]
		}
		operands(i, func(id int) { uses[id]++ })
		if c := slots[i.Name]; i.Op == ir.OpStore && c != nil && (c.fixed || c.table && c.storage == ir.Byte) {
			uses[i.X]--
		}
	}
	for pc, i := range code {
		mapping[pc] = len(f.Code)
		if i.Op == ir.OpAddr && uses[i.Dst] == 0 {
			continue
		}
		emitSlot := func(op ir.Operation, name string, x int, typ ir.Type) int {
			id := len(f.Temps)
			f.Temps = append(f.Temps, typ)
			f.Code = append(f.Code, ir.Inst{Op: op, Name: name, X: x, Dst: id, Line: i.Line, Origin: i.Origin, Optimization: i.Optimization})
			return id
		}
		switch i.Op {
		case ir.OpLoad:
			if c := slots[i.Name]; c != nil {
				if c.fixed {
					i.Op, i.Name, i.X = ir.OpAddr, c.bases[0], emitSlot(ir.OpConst, "", 0, ir.Byte)
				} else {
					i.X = emitSlot(ir.OpLoad, i.Name, 0, c.storage)
					i.Op, i.Name = ir.OpConv, ""
					from[i.Dst] = c
				}
			}
		case ir.OpStore:
			if c := slots[i.Name]; c != nil {
				if c.fixed {
					continue
				}
				if x := defs[i.X]; c.table && c.storage == ir.Byte && x != nil {
					i.X = x.X
					if f.Temps[i.X] != c.storage {
						i.X = emitSlot(ir.OpConv, "", i.X, c.storage)
					}
				} else {
					i.X = emitSlot(ir.OpConv, "", i.X, c.storage)
				}
			}
		case ir.OpAdd, ir.OpSub:
			from[i.Dst] = from[i.X]
		case ir.OpIndLoad, ir.OpIndStore:
			ptr := i.X
			if i.Op == ir.OpIndStore {
				ptr = i.Y
			}
			if c := from[ptr]; c != nil {
				i.Name = c.bases[0]
				i.WideIndex = c.storage == ir.Uint
				// Small tables use a relative index. Large tables keep the
				// full CODE address with its known zero tag omitted.
				if c.table && c.storage == ir.Byte {
					i.Op = ir.OpLookup
				}
			}
		}
		f.Code = append(f.Code, i)
	}
	for k, i := range f.Code {
		if i.Op == ir.OpJmp || i.Op == ir.OpJz {
			f.Code[k].Target = mapping[i.Target]
		}
	}
	return mapping
}
