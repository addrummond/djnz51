package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"slices"
)

type borrowedParams map[string][ir.MaxParams]bool

// After verification and inlining, an immutable wide argument can use a
// caller's private scalar directly. Every site must load the same scalar
// without an intervening write or call. No recursion or concurrent entry
// is permitted, and callees cannot write these non-escaping locals.
// Retain the call operands to keep those slots live through argument setup.
func borrowInputs(p *ir.Program) (*ir.Program, borrowedParams) {
	private := map[string]bool{}
	writes := map[string]int{}
	type parameter struct {
		callee string
		index  int
	}
	actual := map[parameter]string{}
	for _, f := range p.Funcs {
		for _, l := range f.Locals {
			private[l.Name] = !l.Volatile
		}
		for _, obj := range f.Objects {
			if obj.Union || obj.Array {
				for _, name := range obj.Members {
					delete(private, name)
				}
			}
		}
	}
	for _, f := range p.Funcs {
		loads := map[int]string{}
		for _, i := range f.Code {
			switch i.Op {
			case ir.OpLoad:
				loads[i.Dst] = i.Name
			case ir.OpStore, ir.OpAStore, ir.OpIndStore:
				writes[i.Name]++
				clear(loads)
			case ir.OpAsm:
				clear(loads)
			case ir.OpCall:
				for j, id := range i.Args {
					k := parameter{i.Name, j}
					name := loads[id]
					if old, seen := actual[k]; seen && old != name {
						name = ""
					}
					actual[k] = name
				}
				clear(loads)
			}
		}
	}
	for name := range addressedObjects(p) {
		delete(private, name)
	}
	aliases := map[string]string{}
	skip := borrowedParams{}
	for _, f := range p.Funcs {
		if len(f.Params) == 0 {
			continue
		}
		last := make([]int, len(f.Temps))
		for pc, i := range f.Code {
			operands(i, func(id int) { last[id] = pc })
		}
		inputs, _ := entryInputs(f, last, false)
		for j, local := range inputs {
			src := actual[parameter{f.Name, j}]
			if private[src] && private[local] && writes[local] == 1 && !f.Params[j].IsByte() {
				aliases[local] = src
				mask := skip[f.Name]
				mask[j] = true
				skip[f.Name] = mask
			}
		}
	}
	if len(aliases) == 0 {
		return p, nil
	}
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	for k, f := range p.Funcs {
		if _, ok := skip[f.Name]; !ok {
			continue
		}
		code := slices.Clone(f.Code)
		for pc, i := range code {
			if i.Op == ir.OpLoad {
				// Follow forwarding chains back to the original owner's frame.
				for aliases[i.Name] != "" {
					i.Name = aliases[i.Name]
				}
				code[pc] = i
			}
		}
		q.Funcs[k].Code = code
	}
	return &q, skip
}
