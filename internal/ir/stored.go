package ir

import "strings"

// A parameter with a known base only needs an offset. A stored address
// forces a full-width parameter, including in helpers it is forwarded to.
// The plan grows monotonically. Only a program discovering such calls
// needs a second lowering pass, after all units have been seen.
type addressPlan struct {
	literalGroups map[string][]string // Distinct literals reaching each formal.
	literalPools  map[string]string   // Shared CODE table for each selected literal.
	cycles        map[string]bool
	current       map[string]bool // Frozen across declarations in one pass.
	full          map[string]bool
	forwards      map[string][]string
	changed       bool
}

func (a *addressPlan) require(name string) {
	if a.full[name] {
		return
	}
	a.full[name] = true
	a.changed = true
	for _, dst := range a.forwards[name] {
		a.require(dst)
	}
}

func (a *addressPlan) forward(src, dst string) {
	if a.full[src] {
		a.require(dst)
		return
	}
	if a.forwards == nil {
		a.forwards = map[string][]string{}
	}
	a.forwards[src] = append(a.forwards[src], dst)
}

func (p *phaseContext) pointerType() Type {
	if p.model.FarPointers {
		return Uint24
	}
	return Uint
}

func (p *phaseContext) fullParam(k int) bool {
	return p.signature.formalType(k).stored != 0 && p.signature.params[k] == p.pointerType()
}

func (p *lowerer) address(base string, x int, t token) int {
	if p.failed || base == "" {
		return x
	}
	wide := !p.fn.Temps[x].IsByte()
	if wide {
		x = p.convert(x, Uint, t)
	} else {
		x = p.convert(x, Byte, t)
	}
	return p.value(p.pointerType(), Inst{Op: OpAddr, Name: base, X: x, WideIndex: wide, Line: t.Line})
}

func (p *frontend) pointerCompatible(t token, kind pointerKind, element Type, src pointerKind, actual Type) {
	if src.volatile() && !kind.volatile() {
		p.fail(t, "pointer assignment discards volatile")
		return
	}
	if !kind.constant() && src.constant() {
		p.fail(t, "pointer assignment discards const")
		return
	}
	if actual != element && element != Void && actual != Void {
		p.fail(t, "incompatible pointer types")
	}
}

func (p *lowerer) bindPointerArgument(d declaration, k int, bases []string, t token, base string, x int) int {
	if d.params[k] == p.pointerType() {
		return p.address(base, x, t)
	}
	dst := formal(d.name, k)
	if base == "" {
		p.addresses.require(dst)
	} else if strings.HasPrefix(base, "$") {
		p.addresses.forward(base, dst)
	}
	bases[k] = base
	return x
}

// A displacement can cover the entire array including one past its end.
// An extern declaration without a bound may refer to a multi-page table.
func (p *lowerer) wideBase(name string) bool {
	if p.wide[name] {
		return true
	}
	// The token of an aggregate copy can refer to the destination.
	for _, o := range p.program.Objects {
		if o.Name == name && o.Array {
			return o.Size >= 256
		}
	}
	for _, o := range p.fn.Objects {
		if o.Name == name && o.Array {
			return o.Size >= 256
		}
	}
	if strings.HasPrefix(name, "literal.") {
		for _, t := range p.program.Tables {
			if t.Name == name {
				return len(t.Data) >= 256
			}
		}
	}
	return false
}

func (p *lowerer) indexedAddress(name string, x int, at token) int {
	if p.failed {
		return -1
	}
	if p.wideBase(name) {
		return p.address(name, x, at)
	}
	return p.address(name, p.convert(x, Byte, at), at)
}
