package mcs51

import (
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// All addressable byte arrays fit a single page. For a defined access
// the low byte of an additive subscript is enough to form the address.
type subscript struct {
	terms  []string
	offset byte
}

// At most 24 definitions are visible to the matcher. Scan the
// window backwards to find the most recent definition without a map.
type indexDefs []ir.Inst

func (d indexDefs) get(id int) ir.Inst {
	for i := len(d) - 1; i >= 0; i-- {
		if d[i].Dst == id {
			return d[i]
		}
	}
	return ir.Inst{}
}

func (s *subscript) collect(f ir.Func, defs indexDefs, id int) bool {
	v := defs.get(id)
	switch v.Op {
	case ir.OpConv:
		return s.collect(f, defs, v.X)
	case ir.OpAdd:
		return s.collect(f, defs, v.X) && s.collect(f, defs, v.Y)
	case ir.OpConst:
		s.offset += byte(v.Value)
	case ir.OpLoad:
		s.terms = append(s.terms, v.Name)
	case ir.OpParam:
		if f.Temps[v.Dst] != ir.Byte {
			return false
		}
		s.terms = append(s.terms, paramKey(v.Value))
	default:
		return false
	}
	return true
}
func (s subscript) address(a *Asm, data map[string]int, name string) {
	base := (data[name] + int(s.offset)) & 255
	if len(s.terms) == 0 {
		a.emit(opMOVRI, 0, base)
		return
	}
	a.emit(opMOVAD, data[s.terms[0]])
	for _, n := range s.terms[1:] {
		a.emit(opADD, data[n])
	}
	if base != 0 {
		a.emit(opADDI, base)
	}
	a.emit(opMOVR0A)
}

// An immediately preceding constant store leaves its address in R0.
type storeCursor struct {
	next         int
	array, index string
	offset       byte
}

func independentIndex(f ir.Func, name string) bool {
	for _, v := range f.Locals {
		if v.Name == name {
			for _, o := range f.Objects {
				if slices.Contains(o.Members, name) {
					return false
				}
			}
			return !v.Volatile
		}
	}
	for n := range f.Params {
		if paramKey(uint64(n)) == name {
			return true
		}
	}
	return false
}

// Select compound indexing and adjacent div/mod from a closed tree.
// Reordering is confined to ordinary direct objects with disjoint storage.
func indexed(f ir.Func, pc int, leaders []bool, uses []int, loc map[string]place.Location, vol map[string]bool, cursor *storeCursor) (int, emitter) {
	var defs indexDefs
	code := f.Code[pc:]
	for k, i := range code {
		if k >= 24 || k > 0 && leaders[pc+k] {
			break
		}
		switch i.Op {
		case ir.OpLoad, ir.OpALoad, ir.OpStore, ir.OpAStore:
			if i.Op == ir.OpALoad && !f.Temps[i.Dst].IsByte() || i.Op == ir.OpAStore && !f.Temps[i.X].IsByte() {
				return 0, nil
			}
			if loc[i.Name].Space != place.DATA || vol[i.Name] {
				return 0, nil
			}
		case ir.OpParam, ir.OpConst, ir.OpConv, ir.OpAdd, ir.OpMod, ir.OpMul:
		default:
			return 0, nil
		}
		if i.Op == ir.OpStore || i.Op == ir.OpAStore {
			if !closed(code[:k+1]) {
				return 0, nil
			}
			plain := func(id int) ir.Inst {
				v := defs.get(id)
				for v.Op == ir.OpConv {
					v = defs.get(v.X)
				}
				return v
			}
			x := plain(i.X)
			var src, dst subscript
			if x.Op == ir.OpALoad && !src.collect(f, defs, x.X) {
				return 0, nil
			}
			if i.Op == ir.OpAStore && !dst.collect(f, defs, i.Y) {
				return 0, nil
			}
			if i.Op == ir.OpStore && (x.Op != ir.OpALoad || f.Temps[i.X] != ir.Byte) {
				return 0, nil
			}
			// Capture only scalar operands in emitters. Capturing f or the
			// range variable makes even failed matches allocate entire IR records.
			dest, store := i.Name, i.Op == ir.OpStore

			// Restrict reuse to scalar locals and parameters that cannot
			// alias the array. A branch target needs a fresh address.
			if x.Op == ir.OpConst && len(dst.terms) == 1 && independentIndex(f, dst.terms[0]) {
				index := dst.terms[0]
				step := cursor.next == pc && !leaders[pc] && cursor.array == dest &&
					cursor.index == index && cursor.offset+1 == dst.offset
				*cursor = storeCursor{pc + k + 1, dest, index, dst.offset}
				return pc + k, func(a *Asm, data map[string]int, _ func(int) string) {
					if step {
						a.emit(opINC, 0)
					} else {
						dst.address(a, data, dest)
					}
					a.emit(opMOVAtR0I, int(byte(x.Value)))
				}
			}
			if len(dst.terms) < 2 && len(src.terms) < 2 && dst.offset == 0 && src.offset == 0 {
				return 0, nil
			}
			switch x.Op {
			case ir.OpALoad, ir.OpLoad, ir.OpConst:
				return pc + k, func(a *Asm, data map[string]int, _ func(int) string) {
					if x.Op == ir.OpALoad {
						src.address(a, data, x.Name)
						a.emit(opMOVAAtR0)
						if store {
							a.emit(opMOVDA, data[dest])
							return
						}
						a.emit(opMOVRA, 1)
					}
					dst.address(a, data, dest)
					switch x.Op {
					case ir.OpALoad:
						a.emit(opMOVAR, 1)
					case ir.OpLoad:
						a.emit(opMOVAD, data[x.Name])
					case ir.OpConst:
						a.emit(opMOVAtR0I, int(byte(x.Value)))
						return
					}
					a.emit(opMOVAtR0A)
				}
			case ir.OpAdd:
				// Recognize a scaled remainder written to an array before
				// updating the dividend. The index must survive the update.
				bias, mul := defs.get(x.X), defs.get(x.Y)
				rem, scale := plain(mul.X), defs.get(mul.Y)
				dividend, divisor := defs.get(rem.X), plain(rem.Y)
				if bias.Op != ir.OpConst || mul.Op != ir.OpMul || scale.Op != ir.OpConst || rem.Op != ir.OpMod || dividend.Op != ir.OpLoad || f.Temps[dividend.Dst].Signed() || divisor.Op != ir.OpConst || divisor.Value == 0 || divisor.Value > 128 {
					return 0, nil
				}
				name := dividend.Name
				for _, term := range dst.terms {
					if term == name {
						return 0, nil
					}
				}
				end := matchingQuotient(f, pc+k+1, leaders, uses, name, divisor.Value)
				if end < 0 {
					return 0, nil
				}
				size := width(f.Temps[dividend.Dst])
				divLine := f.Code[end-1].Line // div immediately precedes its store
				return end, func(a *Asm, data map[string]int, label func(int) string) {
					shiftDividePair(a, label(pc)+".divide", label(pc)+".next", data[name], size, int(divisor.Value), rem.Line, divLine)
					dst.address(a, data, dest)
					a.emit(opMOVAR, 1)
					a.emit(opMOVDI, 0xf0, int(byte(scale.Value)))
					a.emit(opMULAB)
					a.emit(opADDI, int(byte(bias.Value)))
					a.emit(opMOVAtR0A)
				}
			}
			return 0, nil
		}
		if i.Dst < 0 || uses[i.Dst] != 1 || f.Temps[i.Dst] == ir.Sbyte {
			return 0, nil
		}
		defs = code[:k+1]
	}
	return 0, nil
}

func matchingQuotient(f ir.Func, pc int, leaders []bool, uses []int, name string, n uint64) int {
	c := f.Code[pc:]
	if len(c) < 4 || c[0].Op != ir.OpLoad || c[0].Name != name || c[1].Op != ir.OpConst || c[1].Value != n {
		return -1
	}
	j := 2
	if c[j].Op == ir.OpConv && c[j].X == c[1].Dst {
		j++
	}
	if len(c) <= j+1 || c[j].Op != ir.OpDiv || c[j].X != c[0].Dst || c[j].Y != c[j-1].Dst || c[j+1].Op != ir.OpStore || c[j+1].X != c[j].Dst || c[j+1].Name != name {
		return -1
	}
	for k := 0; k <= j+1; k++ {
		if leaders[pc+k] || k <= j && uses[c[k].Dst] != 1 {
			return -1
		}
	}
	return pc + j + 1
}
