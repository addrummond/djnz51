package ir

// An attribute in the device source names a vector without changing the
// peripheral's enable, priority or acknowledgement policy.
func (p *frontend) bindInterrupt(d declaration, v, priority int) {
	prog := p.module
	if !prog.FirmwareIRQs && len(prog.Interrupts) > 0 {
		p.fail(d.pos, "cannot combine -irq with source interrupt attributes")
		return
	}
	if prog.Interrupts == nil {
		prog.Interrupts = map[int]string{}
	}
	if old, ok := prog.Interrupts[v]; ok && old != d.name {
		p.fail(d.pos, "interrupt vector %d already assigned to %s", v, old)
		return
	}
	prog.FirmwareIRQs = true
	prog.Interrupts[v] = d.name
	if priority != 0 {
		if prog.IRQPriorities == nil {
			prog.IRQPriorities = map[int]int{}
		}
		prog.IRQPriorities[v] = priority
	}
}

// Device libraries can share ordinary objects with their interrupt
// handlers. Preserve observable accesses across these contexts even
// when the declarations omit volatile. An escaped address may reach
// another context through a stored pointer.
func (p *Program) preserveShared(owners map[string]string) {
	owner := map[string]string{}
	shared := p.escapedGlobals()
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			switch i.Op {
			case OpLoad, OpStore, OpALoad, OpAStore:
				if prev := owner[i.Name]; prev != "" && prev != owners[f.Name] {
					shared[i.Name] = true
				}
				owner[i.Name] = owners[f.Name]
			}
		}
	}
	for _, o := range p.Objects {
		if o.Union {
			for _, name := range o.Members {
				shared[name] = true
			}
		}
	}
	for j, g := range p.Globals {
		if shared[g.Name] && !g.Volatile {
			if p.ImplicitVolatile == nil {
				p.ImplicitVolatile = map[string]bool{}
			}
			p.ImplicitVolatile[g.Name] = true
			p.Globals[j].Volatile = true
		}
	}
}

// A stored address into one field can be used to reach other fields
// through a void pointer. Treat the backing object as a sharing unit.
func (p *Program) escapedGlobals() map[string]bool {
	escaped := map[string]bool{}
	for _, r := range p.Addresses {
		escaped[r.Base] = true
	}
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			if i.Op == OpAddr {
				escaped[i.Name] = true
			}
		}
	}
	for _, o := range p.Objects {
		for _, m := range o.Members {
			if escaped[m] {
				for _, n := range o.Members {
					escaped[n] = true
				}
				break
			}
		}
	}
	return escaped
}
