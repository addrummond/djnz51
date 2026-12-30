package ir

import (
	"fmt"
	"maps"
	"slices"
)

// Address-taken scalars behave like one-element arrays. Use the same
// storage for direct accesses and pointer accesses, including accesses to
// the private copy of a parameter in a caller's frame.
func (p *Program) addressScalars() {
	taken := map[string]bool{}
	for _, names := range p.tls {
		for old, name := range names {
			taken[old] = true
			taken[name] = true
		}
	}
	for _, r := range p.Addresses {
		taken[r.Base] = true
	}
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			for base := range i.addressBases {
				taken[base] = true
			}
		}
	}
	if len(taken) == 0 {
		return
	}
	scalars := map[string]bool{}
	register := func(vars []Global, objects *[]Object) {
		for _, o := range *objects {
			delete(taken, o.Name)
			for _, member := range o.Members {
				delete(taken, member)
			}
		}
		for _, v := range vars {
			if taken[v.Name] {
				*objects = append(*objects, Object{Name: v.Name, Array: true, Members: []string{v.Name}, Size: scalarSize(v.Type)})
				// A pointer needs a byte address. Boolean conversions
				// are already explicit in the stores to this object.
				delete(p.Bools, v.Name)
				scalars[v.Name] = true
			}
		}
	}
	register(p.Globals, &p.Objects)
	for j := range p.Funcs {
		f := &p.Funcs[j]
		register(f.Locals, &f.Objects)
	}
	if len(scalars) == 0 {
		return
	}
	for j := range p.Funcs {
		f := &p.Funcs[j]
		var zeros constantInsertions
		for pc, i := range f.Code {
			if scalars[i.Name] && (i.Op == OpLoad || i.Op == OpStore) {
				zero := zeros.before(f, pc, Int, 0)
				if i.Op == OpLoad {
					i.Op = OpALoad
					i.X = zero
				} else {
					i.Op = OpAStore
					i.Y = zero
				}
				f.Code[pc] = i
			}
		}
		zeros.apply(f)
	}
}

// Each specialization owns distinct frame objects. Static storage and
// CODE tables retain their identities, including block-scope statics.
func cloneFrame(f *Func) {
	names := map[string]string{}
	prefix := "@" + f.Name + "."
	f.Locals = slices.Clone(f.Locals)
	for k, v := range f.Locals {
		names[v.Name] = prefix + v.Name
		f.Locals[k].Name = names[v.Name]
	}
	f.Objects = slices.Clone(f.Objects)
	for k := range f.Objects {
		o := &f.Objects[k]
		o.Name = prefix + o.Name
		o.Members = slices.Clone(o.Members)
		for n, name := range o.Members {
			o.Members[n] = names[name]
		}
	}
	for k := range f.Code {
		i := &f.Code[k]
		if name, ok := names[i.Name]; ok {
			i.Name = name
		}
		if i.Op == OpCall {
			for j, base := range i.Bases {
				if name, ok := names[base]; ok {
					i.Bases[j] = name
				}
			}
		}
	}
}

// Propagate concrete bases through the acyclic call graph. Calls with the
// same bases share code even when the offsets differ. Specialize before
// placement so each copy sees the actual caller frame and memory spaces.
func (p *Program) resolvePointers(groups map[string]*readerGroup) error {
	p.addressScalars()
	// A foreground call and a preempting interrupt must never share
	// parameter slots, automatic objects or recursive save areas. Include
	// the entry point in the existing pointer specialization key so that
	// nested calls and callback dispatchers inherit the same ownership.
	type context struct {
		root  string
		name  string
		bases [MaxParams]string
	}
	originals := slices.Clone(p.Funcs)
	index := map[string]int{}
	for k, f := range originals {
		index[f.Name] = k
	}
	tables := map[string]bool{}
	for _, t := range p.Tables {
		tables[t.Name] = true
	}
	var queue []context
	instances := map[context]int{}
	counts := map[string]int{}
	firstRoot := map[string]string{}
	bind := func(c context) string {
		if k, ok := instances[c]; ok {
			return p.Funcs[k].Name
		}
		k := index[c.name]
		if n := counts[c.name]; n > 0 {
			k = len(p.Funcs)
			name := fmt.Sprintf("%s.base%d", c.name, n)
			if firstRoot[c.name] != c.root {
				name = fmt.Sprintf("%s.irq%d", c.name, n)
			}
			p.Funcs = append(p.Funcs, Func{Name: name})
		} else {
			firstRoot[c.name] = c.root
		}
		counts[c.name]++
		instances[c] = k
		queue = append(queue, c)
		return p.Funcs[k].Name
	}
	bind(context{name: "main", root: "main"})
	for _, root := range p.ThreadRoots {
		bind(context{name: root, root: root})
	}
	for _, vector := range slices.Sorted(maps.Keys(p.Interrupts)) {
		root := p.Interrupts[vector]
		bind(context{name: root, root: root})
	}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		k := instances[c]
		f := originals[index[c.name]]
		f.Code = slices.Clone(f.Code)
		for pc := range f.Code {
			f.Code[pc].Bases = slices.Clone(f.Code[pc].Bases)
			if k >= len(originals) {
				f.Code[pc].Args = slices.Clone(f.Code[pc].Args)
			}
		}
		if k >= len(originals) {
			f.Name = p.Funcs[k].Name
			f.Temps = slices.Clone(f.Temps)
			f.Params = slices.Clone(f.Params)
			f.Internal = true
			cloneFrame(&f)
		}
		f.Arguments = slices.Clone(f.Arguments)
		targets := map[string]string{}
		for j, name := range c.bases {
			if name != "" {
				key := formal(c.name, j)
				targets[key] = name
				if groups != nil {
					if groups[key] == nil {
						groups[key] = inspectReader(f, key)
					}
					g := groups[key]
					g.functions = append(g.functions, f.Name)
					if !slices.Contains(g.bases, name) {
						g.bases = append(g.bases, name)
					}
				}
				if j < len(f.Arguments) {
					f.Arguments[j].Base = name
				}
			}
		}
		for pc := range f.Code {
			i := &f.Code[pc]
			if tls := p.tls[c.root]; tls != nil {
				if name := tls[i.Name]; name != "" {
					i.Name = name
				}
				for j, b := range i.Bases {
					if name := tls[b]; name != "" {
						i.Bases[j] = name
					}
				}
			}
			switch i.Op {
			case OpCall:
				for j, base := range i.Bases {
					if target, ok := targets[base]; ok {
						i.Bases[j] = target
					}
				}
				ctx := context{name: i.Name, root: c.root}
				copy(ctx.bases[:], i.Bases)
				i.Name = bind(ctx)
			case OpAddr, OpALoad, OpAStore:
				if target, ok := targets[i.Name]; ok {
					i.Name = target
					if tables[target] {
						switch i.Op {
						case OpAStore:
							return fmt.Errorf("%s:%d: write to CODE memory", f.File, i.Line)
						case OpALoad:
							i.Op = OpLookup
						}
					}
				}
			}
			if err := resolveStructMembers(i, targets); err != nil {
				return fmt.Errorf("%s:%d: %w", f.File, i.Line, err)
			}
		}
		p.Funcs[k] = f
	}
	return nil
}
