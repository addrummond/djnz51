package ir

// Scalar globals with no writes or aliases retain their initial selectors.
// Exclude aggregate members, whose storage can have other names.
func (p *Program) initialSelectors() map[string]uint64 {
	values := map[string]uint64{}
	for _, v := range p.Globals {
		if v.Type != Uint || v.Volatile {
			continue
		}
		data := p.Initial[v.Name]
		if len(data) == 0 {
			values[v.Name] = 0
		} else if len(data) == 2 {
			values[v.Name] = tableValue(data, 0, 2)
		}
	}
	for _, o := range p.Objects {
		for _, m := range o.Members {
			delete(values, m)
		}
	}
	for _, r := range p.Addresses {
		delete(values, r.Base)
		delete(values, r.Destination)
	}
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			if i.Op == OpStore || i.Op == OpAStore || i.Op == OpAddr {
				delete(values, i.Name)
			}
			for _, base := range i.Bases {
				delete(values, base)
			}
		}
	}
	return values
}

// Slot-wide flow is deliberately conservative. At a particular call the
// selector may already be known, even when the slot has many targets.
// Keep this proof local to one basic block. A join invalidates it.
func (g *callbackGraph) knownSelectors(p *Program) map[*Inst]map[string]bool {
	names := map[uint64]string{}
	for name, id := range g.ids {
		names[id] = name
	}
	parts := map[string]codePart{}
	widths := map[string]int{}
	for _, v := range p.Globals {
		widths[v.Name] = v.Type.Width()
		if _, ok := p.constants[v.Name]; ok {
			parts[v.Name] = codePart{name: v.Name}
		}
	}
	for _, o := range p.Objects {
		if _, ok := p.constants[o.Name]; !ok {
			continue
		}
		o.constantParts(parts, widths)
	}
	// Relocated object addresses still contain placeholder bytes. They
	// cannot establish a selector or the value of a guard at this stage.
	relocated := map[string]bool{}
	for _, r := range p.Addresses {
		relocated[r.Destination] = true
	}
	globals := p.initialSelectors()
	known := map[*Inst]map[string]bool{}
	for _, f := range p.Funcs {
		if !g.hasIndirectCall(f) {
			continue
		}
		// Only a private scalar without an alias can retain a known value
		// across other writes and calls. Aggregates can have overlapping views.
		private := map[string]bool{}
		for _, l := range f.Locals {
			if !l.Volatile && l.Type == Uint {
				private[l.Name] = true
			}
		}
		for _, o := range f.Objects {
			for _, m := range o.Members {
				delete(private, m)
			}
		}
		joins := map[int]bool{}
		for _, i := range f.Code {
			if i.Op == OpJmp || i.Op == OpJz {
				joins[i.Target] = true
			}
			if i.Op == OpAddr || i.Op == OpAStore {
				delete(private, i.Name)
			}
			for _, base := range i.Bases {
				delete(private, base)
			}
		}
		slots := map[string]uint64{}
		temps := map[int]uint64{}
		skipped := false
		for pc := range f.Code {
			i := &f.Code[pc]
			if joins[pc] {
				skipped = false
				clear(slots)
				clear(temps)
			}
			// The fallthrough of a known-false test is unreachable until
			// the next branch target. This includes optional zero-initialized hooks.
			if skipped {
				if i.Op == OpCall && g.sites[i.Name] != nil {
					known[i] = map[string]bool{"": true}
				}
				continue
			}
			if i.definesTemp() {
				delete(temps, i.Dst)
			}
			switch i.Op {
			case OpConst:
				temps[i.Dst] = i.Value
			case OpStore:
				if private[i.Name] {
					if v, ok := temps[i.X]; ok {
						slots[i.Name] = v
					} else {
						delete(slots, i.Name)
					}
				}
			case OpALoad, OpLoad:
				if i.Volatile || f.Temps[i.Dst] != Uint {
					continue
				}
				if i.Op == OpLoad {
					if v, ok := globals[i.Name]; ok {
						temps[i.Dst] = v
						continue
					}
					if v, ok := slots[i.Name]; ok {
						temps[i.Dst] = v
						continue
					}
				}
				part, ok := parts[i.Name]
				if !ok || relocated[part.name] {
					continue
				}
				data := p.Initial[part.name]
				off := part.offset
				if i.Op == OpALoad {
					index, ok := temps[i.X]
					if !ok || index >= uint64(len(data)) {
						continue
					}
					off += int(index)
				}
				if off+2 <= len(data) {
					temps[i.Dst] = tableValue(data, off, 2)
				}
			case OpCall:
				if g.sites[i.Name] != nil {
					selector := i.Args[len(i.Args)-1]
					if name := names[temps[selector]]; name != "" {
						known[i] = map[string]bool{name: true}
					}
				}
			case OpJmp, OpJz, OpRet, OpAsm:
				if v, ok := temps[i.X]; i.Op == OpJz && ok && v == 0 {
					skipped = true
				}
				clear(slots)
				clear(temps)
			}
		}
	}
	return known
}

func (g *callbackGraph) hasIndirectCall(f Func) bool {
	for _, i := range f.Code {
		if i.Op == OpCall && g.sites[i.Name] != nil {
			return true
		}
	}
	return false
}
