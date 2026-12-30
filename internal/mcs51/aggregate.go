package mcs51

import (
	"maps"
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// A member's offset is relative to its owning object. Only the first
// member reserves storage for the group in the frame.
type localPart struct {
	first        string
	offset, size int
}

func localParts(f ir.Func) map[string]localPart {
	parts := make(map[string]localPart, len(f.Locals))
	for _, l := range f.Locals {
		parts[l.Name] = localPart{first: l.Name, size: width(l.Type)}
	}
	for _, o := range f.Objects {
		offset := 0
		for j, name := range o.Members {
			member := localPart{first: o.Members[0], offset: offset}
			if j == 0 {
				member.size = o.Size
			}
			if !o.Union {
				offset += parts[name].size
			}
			parts[name] = member
		}
	}
	return parts
}

// An address of a struct is formed from its first member. A pointer
// derived from it can reach any other member, even in another function.
func addressedObjects(p *ir.Program) map[string]bool {
	taken := map[string]bool{}
	for _, r := range p.Addresses {
		taken[r.Base] = true
	}
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			if i.Op == ir.OpAddr || i.Op == ir.OpAStore {
				taken[i.Name] = true
			}
		}
	}
	if len(taken) == 0 {
		return taken
	}
	expand := func(objects []ir.Object) {
		for _, o := range objects {
			if !o.Array && slices.ContainsFunc(o.Members, func(name string) bool { return taken[name] }) {
				for _, name := range o.Members {
					taken[name] = true
				}
			}
		}
	}
	expand(p.Objects)
	for _, f := range p.Funcs {
		expand(f.Objects)
	}
	return taken
}

// Direct-only peepholes may use name inequality as proof of nonaliasing.
// Union members need the ordinary load-before-store path.
func unionMembers(p *ir.Program) map[string]bool {
	result := map[string]bool{}
	add := func(objects []ir.Object) {
		for _, o := range objects {
			if o.Union {
				for _, name := range o.Members {
					result[name] = true
				}
			}
		}
	}
	add(p.Objects)
	for _, f := range p.Funcs {
		add(f.Objects)
	}
	return result
}

// Startup clears the allocated regions first. Emit only nonzero bytes
// and finish before enabling interrupts, regardless of the target space.
func initializeValues(a *Asm, r place.Result, initial map[string][]byte, clearZero bool) {
	for _, name := range slices.Sorted(maps.Keys(initial)) {
		loc := r.Locations[name]
		for k, b := range initial[name] {
			if b == 0 && !clearZero {
				continue
			}
			addr := loc.Address + k
			switch loc.Space {
			case place.DATA:
				a.emit(opMOVDI, addr, int(b))
			case place.BIT:
				if b == 0 {
					a.emit(opCLRBIT, addr)
				} else {
					a.emit(opSETBIT, addr)
				}
			case place.IDATA:
				a.emit(opMOVRI, 0, addr)
				a.emit(opMOVAI, int(b))
				a.emit(opMOVAtR0A)
			case place.XDATA:
				a.emit(opMOVDI, 0x83, addr>>8)
				a.emit(opMOVDI, 0x82, addr&255)
				a.emit(opMOVAI, int(b))
				a.emit(opMOVXAtDPTRA)
			}
		}
	}
}

// Resolve pointer constants after placement and before interrupts. R5–R7
// are scratch registers until control enters C code. CODE addresses use
// the same linker fixups as runtime address expressions.
func initializeAddresses(a *Asm, r Map, entries []ir.AddressInit) {
	for _, e := range entries {
		loc := r.Placement.Locations[e.Destination]
		if loc.Space == place.Unspecified {
			continue
		} // Resolved by fixTablePointers.
		base := r.Locations[e.Base]
		n := 2
		if a.far {
			n = 3
		}
		if base.Space != place.Unspecified {
			ptr := a.ramBase(base) + e.Addend
			for j := range n {
				a.emit(opMOVDI, 5+j, ptr>>(8*j)&255)
			}
		} else {
			address(a, base, e.Base, 5, literalBase, []byte{byte(e.Addend), byte(e.Addend >> 8)}, e.Addend > 255)
		}
		for j := range n {
			dst := loc.Address + e.Offset + j
			switch loc.Space {
			case place.DATA:
				a.emit(opMOVDD, dst, 5+j)
			case place.IDATA:
				a.emit(opMOVRI, 0, dst)
				a.emit(opMOVAD, 5+j)
				a.emit(opMOVAtR0A)
			case place.XDATA:
				a.emit(opMOVDI, 0x83, dst>>8)
				a.emit(opMOVDI, 0x82, dst&255)
				a.emit(opMOVAD, 5+j)
				a.emit(opMOVXAtDPTRA)
			}
		}
	}
}
