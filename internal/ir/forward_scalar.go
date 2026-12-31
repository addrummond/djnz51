package ir

import "slices"

// PrivateScalars maps nonvolatile, unaliased scalar slots to the only
// function that can observe them. Specialized calls and borrowed inputs
// can access another function's slots by name.
func (p *Program) PrivateScalars() map[string]string {
	owner := map[string]string{}
	for _, f := range p.Funcs {
		for _, l := range f.Locals {
			if !l.Volatile {
				owner[l.Name] = f.Name
			}
		}
		for _, o := range f.Objects {
			for _, n := range o.Members {
				delete(owner, n)
			}
		}
	}
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			if i.Name != "" && (i.Volatile || i.Atomic != nil || i.Op != OpLoad && i.Op != OpStore || owner[i.Name] != f.Name) {
				delete(owner, i.Name)
			}
			for _, base := range i.Bases {
				delete(owner, base)
			}
		}
	}
	return owner
}

// ForwardScalars removes private scalar slots whose every read can use a
// temporary from the same basic block. Keep the original producer, including
// any side effects. A jump into the block invalidates the available values.
func (p *Program) ForwardScalars(eligible func(string) bool) (*Program, []int) {
	return p.forwardScalars(eligible, false)
}

// ForwardPrivateValues also allows a private temporary to span a call.
// The callee cannot access the slot and the allocator preserves live inputs.
func (p *Program) ForwardPrivateValues() (*Program, []int) {
	return p.forwardScalars(nil, true)
}

func (p *Program) forwardScalars(eligible func(string) bool, across bool) (*Program, []int) {
	owner := p.PrivateScalars()
	var q *Program
	var pcs []int
	for j, f := range p.Funcs {
		if len(f.Locals) == 0 {
			continue
		}
		starts := make([]bool, len(f.Code))
		for _, i := range f.Code {
			if i.Op == OpJmp || i.Op == OpJz {
				starts[i.Target] = true
			}
		}
		values := map[string]int{}
		used := map[string]bool{}
		for pc, i := range f.Code {
			if starts[pc] {
				clear(values)
			}
			switch i.Op {
			case OpCall:
				if !across {
					clear(values)
				}
			case OpJmp, OpJz, OpRet, OpAsm:
				clear(values)
			case OpStore:
				values[i.Name] = i.X
			case OpLoad:
				if owner[i.Name] != f.Name || eligible != nil && !eligible(i.Name) {
					continue
				}
				if id, ok := values[i.Name]; !ok || f.Temps[id] != f.Temps[i.Dst] {
					delete(owner, i.Name)
					delete(used, i.Name)
				} else {
					used[i.Name] = true
				}
			}
		}
		if len(used) == 0 {
			continue
		}
		if q == nil {
			next := *p
			next.Funcs = slices.Clone(p.Funcs)
			q = &next
		}
		clear(values)
		aliases := map[int]int{}
		code := slices.Clone(f.Code)
		for pc, i := range code {
			if len(aliases) > 0 {
				i.Args = slices.Clone(i.Args)
				i.operands(func(id *int) {
					if src, ok := aliases[*id]; ok {
						*id = src
					}
				})
				code[pc] = i
			}
			if used[i.Name] {
				if i.Op == OpStore {
					values[i.Name] = i.X
				} else {
					aliases[i.Dst] = values[i.Name]
				}
			}
		}
		mapping := f.filterCode(code, func(_ int, i Inst) bool { return !used[i.Name] })
		f.Locals = slices.DeleteFunc(slices.Clone(f.Locals), func(l Global) bool { return used[l.Name] })
		q.Funcs[j] = f
		if f.Name == "main" {
			pcs = mapping
		}
	}
	if q == nil {
		return p, nil
	}
	return q, pcs
}

// ForwardCallResults keeps a freshly returned value in the expression
// that immediately consumes it. Do this before comparing call graphs so
// frame pressure and inlining choices reflect the removed slots.
func (p *Program) ForwardCallResults() (*Program, []int) {
	candidates := map[string]bool{}
	for _, f := range p.Funcs {
		for pc, i := range f.Code {
			if i.Op != OpLoad && i.Op != OpStore {
				continue
			}
			if i.Op == OpStore {
				_, seen := candidates[i.Name]
				candidates[i.Name] = !seen && pc > 0 && pc+1 < len(f.Code) && f.Code[pc-1].Op == OpCall && f.Code[pc-1].Dst == i.X && f.Code[pc+1].Op == OpLoad && f.Code[pc+1].Name == i.Name
			} else if pc == 0 || f.Code[pc-1].Op != OpStore || f.Code[pc-1].Name != i.Name {
				candidates[i.Name] = false
			}
		}
	}
	for _, ok := range candidates {
		if ok {
			return p.ForwardScalars(func(n string) bool { return candidates[n] })
		}
	}
	return p, nil
}
