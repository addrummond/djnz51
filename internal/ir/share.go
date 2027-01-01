package ir

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
)

// TableAliases includes only immutable CODE objects observed through indexed
// reads. Even equal payloads can have different addresses or relocations.
func (p *Program) TableAliases() map[string]string {
	if len(p.Tables) < 2 {
		return nil
	}
	blocked := map[string]bool{}
	for n := range p.FixedCode {
		blocked[n] = true
	}
	for _, r := range p.Addresses {
		blocked[r.Base], blocked[r.Destination] = true, true
	}
	for _, f := range p.Funcs {
		for _, a := range f.Arguments {
			blocked[a.Base] = true
		}
		for _, i := range f.Code {
			if i.Op != OpLookup || i.Volatile {
				blocked[i.Name] = true
			}
			for _, b := range i.Bases {
				blocked[b] = true
			}
		}
	}
	seen := map[string]string{}
	var aliases map[string]string
	for _, t := range p.Tables {
		if blocked[t.Name] {
			continue
		}
		if n := seen[string(t.Data)]; n != "" {
			if aliases == nil {
				aliases = map[string]string{}
			}
			aliases[t.Name] = n
		} else {
			seen[string(t.Data)] = t.Name
		}
	}
	return aliases
}

// Compare typed instructions, not spelling or source positions. Only
// private scalar slots are interchangeable. References to static storage
// and specialized pointer bases retain their exact linked identities.
func functionShape(f Func, aliases map[string]string) Func {
	f.Name, f.File, f.DefinitionLine, f.EndLine, f.lineFiles = "", "", 0, 0, nil
	f.Arguments = slices.Clone(f.Arguments)
	for j := range f.Arguments {
		f.Arguments[j].Name = ""
	}
	f.Locals = slices.Clone(f.Locals)
	names := map[string]string{}
	for j, l := range f.Locals {
		slot := "#" + strconv.Itoa(j)
		names[l.Name] = slot
		f.Locals[j].Name = slot
	}
	f.Code = slices.Clone(f.Code)
	for j := range f.Code {
		i := &f.Code[j]
		i.Line, i.Origin, i.Optimization = 0, "", nil
		i.access = nil
		if name := names[i.Name]; name != "" {
			i.Name = name
		} else if name := aliases[i.Name]; name != "" && (i.Op == OpCall || i.Op == OpLookup) {
			i.Name = name
		}
	}
	return f
}

// ShareDefinitions creates a size candidate after callback selector assignment
// and pointer specialization. Calls may share an implementation without
// changing the distinct selector values used by C function comparisons.
func (p *Program) ShareDefinitions() *Program {
	aliases := p.TableAliases()
	if aliases == nil {
		aliases = map[string]string{}
	}
	owners, err := p.entryOwners(nil, false)
	if err != nil {
		return p
	}
	defs := map[string]*Func{}
	for j := range p.Funcs {
		f := &p.Funcs[j]
		defs[f.Name] = f
	}
	type group struct {
		owner      string
		ops, temps int
	}
	type representative struct {
		name  string
		shape Func
	}
	groups := map[group][]representative{}
	visited := map[string]bool{}
	var visit func(*Func)
	visit = func(f *Func) {
		if f == nil || visited[f.Name] {
			return
		}
		visited[f.Name] = true
		if !f.Internal || f.HasHotAttribute() || f.Recursion != nil || f.SharedFrame || len(f.Objects) != 0 {
			return
		}
		for _, i := range f.Code {
			if i.Assembly() != nil || i.Region != nil || i.Op == OpRequire || i.Op == OpMetadata {
				return
			}
			if i.Op == OpCall {
				visit(defs[i.Name])
			}
		}
		key := group{owners[f.Name], len(f.Code), len(f.Temps)}
		shape := functionShape(*f, aliases)
		for _, other := range groups[key] {
			if reflect.DeepEqual(shape, other.shape) {
				aliases[f.Name] = other.name
				return
			}
		}
		groups[key] = append(groups[key], representative{f.Name, shape})
	}
	for j := range p.Funcs {
		visit(&p.Funcs[j])
	}
	if len(aliases) == 0 {
		return p
	}
	q := *p
	q.Tables = slices.DeleteFunc(slices.Clone(p.Tables), func(t Table) bool { return aliases[t.Name] != "" })
	q.Funcs = nil
	q.Contributors = maps.Clone(p.Contributors)
	if q.Contributors == nil {
		q.Contributors = map[int][]int{}
	}
	for _, f := range p.Funcs {
		if n := aliases[f.Name]; n != "" {
			for j, i := range f.Code {
				ref := defs[n].Code[j].Line
				src := mergeSites(slices.Clone(q.Contributors[ref]), i.Line)
				q.Contributors[ref] = mergeSites(src, p.Contributors[i.Line]...)
			}
			continue
		}
		f.Code = slices.Clone(f.Code)
		for k, i := range f.Code {
			if n := aliases[i.Name]; n != "" && (i.Op == OpCall || i.Op == OpLookup) {
				f.Code[k].Name = n
			}
		}
		q.Funcs = append(q.Funcs, f)
	}
	return &q
}
