package mcs51

import (
	"strconv"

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
	addressed := addressedObjects(p)
	for name := range addressed {
		blocked[name] = true
	}
	for name := range p.Initial {
		blocked[name] = true
	}
	// Static relocations also supply a possible value before any store.
	// Aggregate members can have a different name from the destination.
	for _, a := range p.Addresses {
		blocked[a.Destination] = true
	}
	// Give full pointer parameters distinct nodes in the same copy graph
	// as pointer variables. Every incoming call contributes to the union.
	params := map[string]map[int]string{}
	for _, f := range p.Funcs {
		for _, arg := range f.Arguments {
			j := arg.Slot
			if arg.FullPointer && j >= 0 && j < len(f.Params) && f.Params[j] == pointerType(p) {
				if params[f.Name] == nil {
					params[f.Name] = map[int]string{}
				}
				params[f.Name][j] = "\x00" + f.Name + "." + strconv.Itoa(j)
			}
		}
	}
	assign := func(dst string, x pointerSource) {
		switch {
		case x.name != "":
			copies[x.name] = append(copies[x.name], dst)
		case x.space != 0:
			spaces[dst] |= x.space
		default:
			blocked[dst] = true
		}
	}
	// Carry one-based defining PCs through pointer arithmetic. Resolve a
	// name or memory space only when the pointer escapes or is dereferenced.
	// Zero means unknown, including a temporary defined by a different op.
	var origins []int
	for _, f := range p.Funcs {
		src := resizeScratch(&origins, len(f.Temps))
		clear(src)
		source := func(id int) pointerSource {
			if src[id] == 0 {
				return pointerSource{}
			}
			i := &f.Code[src[id]-1]
			switch i.Op {
			case ir.OpLoad:
				return pointerSource{name: i.Name}
			case ir.OpParam:
				return pointerSource{name: params[f.Name][int(i.Value)]}
			case ir.OpAddr:
				switch m.Locations[i.Name].Space {
				case place.DATA, place.IDATA:
					return pointerSource{space: internalSpace}
				case place.XDATA:
					return pointerSource{space: externalSpace}
				case place.Unspecified:
					return pointerSource{space: codeSpace}
				}
			}
			return pointerSource{}
		}
		for pc := range f.Code {
			i := &f.Code[pc]
			switch i.Op {
			case ir.OpLoad, ir.OpAddr, ir.OpParam:
				src[i.Dst] = pc + 1
			case ir.OpAdd, ir.OpSub:
				if f.Temps[i.Dst] == pointerType(p) {
					src[i.Dst] = src[i.X]
				}
			case ir.OpCall:
				for j, dst := range params[i.Name] {
					assign(dst, source(i.Args[j]))
				}
			case ir.OpStore:
				if f.Temps[i.X] == pointerType(p) {
					assign(i.Name, source(i.X))
				}
			case ir.OpIndLoad, ir.OpIndStore:
				id := i.X
				if i.Op == ir.OpIndStore {
					id = i.Y
				}
				if sites[f.Name] == nil {
					sites[f.Name] = map[int]pointerSource{}
				}
				site := source(id)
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
	variadicSpaces(p, m, addressed, sites)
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
