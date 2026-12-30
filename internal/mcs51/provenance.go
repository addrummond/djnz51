package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

type spaceMask uint8

const (
	internalSpace spaceMask = 1 << iota
	externalSpace
	codeSpace
	wideExternal
	anySpace = internalSpace | externalSpace | codeSpace
)

type pointerSource struct {
	name  string
	space spaceMask
}

// Collect every possible assignment to a pointer after placement, including
// assignments made in other functions and interrupt handlers. Pointer
// indexing and arithmetic preserve the base region for valid dereferences.
func pointerSpaces(p *ir.Program, m Map) map[string]map[int]spaceMask {
	spaces := map[string]spaceMask{}
	copies := map[string][]string{}
	sites := map[string]map[int]pointerSource{}
	blocked := unionMembers(p)
	for name := range addressedObjects(p) {
		blocked[name] = true
	}
	for name := range p.Initial {
		blocked[name] = true
	}
	for _, f := range p.Funcs {
		src := make([]pointerSource, len(f.Temps))
		for pc, i := range f.Code {
			switch i.Op {
			case ir.OpLoad:
				src[i.Dst] = pointerSource{name: i.Name}
			case ir.OpAddr:
				switch m.Locations[i.Name].Space {
				case place.DATA, place.IDATA:
					src[i.Dst].space = internalSpace
				case place.XDATA:
					src[i.Dst].space = externalSpace
				case place.Unspecified:
					src[i.Dst].space = codeSpace
				}
			case ir.OpAdd, ir.OpSub:
				if f.Temps[i.Dst] == pointerType(p) {
					src[i.Dst] = src[i.X]
				}
			case ir.OpStore:
				if f.Temps[i.X] == pointerType(p) {
					x := src[i.X]
					switch {
					case x.name != "":
						copies[x.name] = append(copies[x.name], i.Name)
					case x.space != 0:
						spaces[i.Name] |= x.space
					default:
						blocked[i.Name] = true
					}
				}
			case ir.OpIndLoad, ir.OpIndStore:
				id := i.X
				if i.Op == ir.OpIndStore {
					id = i.Y
				}
				if sites[f.Name] == nil {
					sites[f.Name] = map[int]pointerSource{}
				}
				site := src[id]
				// Compact pointers omit the tag.
				// Name identifies a representative target on the proven page.
				if i.Name != "" {
					site = pointerSource{space: internalSpace}
					switch m.Locations[i.Name].Space {
					case place.XDATA:
						site.space = externalSpace
					case place.Unspecified:
						site.space = codeSpace
					}
				}
				sites[f.Name][pc] = site
			}
		}
	}
	for name := range blocked {
		spaces[name] = anySpace
	}
	// Propagate address assignments through copies, including self
	// increments and saves restored through another variable. A cycle
	// without a known base must also poison any consumers outside it.
	for _, fallback := range []spaceMask{0, anySpace} {
		var work []string
		for name := range copies {
			if spaces[name] == 0 {
				spaces[name] = fallback
			}
			if spaces[name] != 0 {
				work = append(work, name)
			}
		}
		for len(work) > 0 {
			name := work[0]
			work = work[1:]
			for _, dst := range copies[name] {
				if spaces[name]&^spaces[dst] != 0 {
					spaces[dst] |= spaces[name]
					work = append(work, dst)
				}
			}
		}
	}
	out := map[string]map[int]spaceMask{}
	for fn, pcs := range sites {
		out[fn] = map[int]spaceMask{}
		for pc, x := range pcs {
			mask := x.space | spaces[x.name]
			// A tag alone no longer implies a zero high address byte.
			if mask == externalSpace && m.Device().XDATABytes > 256 {
				mask |= wideExternal
			}
			out[fn][pc] = mask
		}
	}
	return out
}
