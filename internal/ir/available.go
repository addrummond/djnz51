package ir

import (
	"maps"
	"slices"
)

// A value number is the defining temporary of an available computation.
// At a join its definition must dominate every incoming edge. Loop headers
// start fresh, so a match never relies on a previous iteration.
type expressionKey struct {
	op    Operation
	name  string
	typ   Type
	x, y  int
	value uint64
	wide  bool
}
type producer struct{ id, pc int }
type available map[expressionKey]producer

func (a available) intersect(b available) {
	for key, v := range a {
		if w, ok := b[key]; !ok || w != v {
			delete(a, key)
		}
	}
}

// MemoryValues records named writes reachable through calls. Aliases
// through addresses and overlapping aggregate views are excluded from
// forwarding. An opaque memory effect terminates all memory facts.
type MemoryValues struct {
	safe   map[string]bool
	writes map[string]map[string]bool
}

func (p *Program) MemoryValues() *MemoryValues {
	m := &MemoryValues{map[string]bool{}, map[string]map[string]bool{}}
	add := func(vars []Global, objects []Object) {
		for _, v := range vars {
			m.safe[v.Name] = !v.Volatile
		}
		for _, o := range objects {
			if o.Union || len(o.Members) > 1 || len(o.RecordTypes) > 0 {
				for _, n := range o.Members {
					delete(m.safe, n)
				}
			}
		}
	}
	add(p.Globals, p.Objects)
	defs := map[string]*Func{}
	for j := range p.Funcs {
		f := &p.Funcs[j]
		defs[f.Name] = f
		add(f.Locals, f.Objects)
	}
	for n := range p.Registers {
		delete(m.safe, n)
	}
	for _, addr := range p.Addresses {
		delete(m.safe, addr.Base)
	}
	var visit func(string) map[string]bool
	visit = func(name string) map[string]bool {
		if w, ok := m.writes[name]; ok {
			return w
		}
		w := map[string]bool{}
		m.writes[name] = map[string]bool{"": true}
		if f := defs[name]; f != nil {
			for _, i := range f.Code {
				switch i.Op {
				case OpAddr:
					delete(m.safe, i.Name)
				case OpStore, OpAStore:
					w[i.Name] = true
				case OpAsm, OpIndStore:
					w[""] = true
				case OpCall:
					maps.Copy(w, visit(i.Name))
				}
			}
		} else {
			w[""] = true
		}
		m.writes[name] = w
		return w
	}
	for _, f := range p.Funcs {
		visit(f.Name)
	}
	return m
}

// IndexedStores includes volatile accesses. A matching write establishes
// where a cell's lifetime begins even when the read itself must remain.
func (m *MemoryValues) IndexedStores(f Func) map[int]int {
	matches := map[int]int{}
	m.analyze(f, matches, nil)
	return matches
}

func (m *MemoryValues) analyze(f Func, matches map[int]int, replace map[int]int) {
	incoming := map[int]available{}
	restart := make([]bool, len(f.Code))
	for pc, i := range f.Code {
		if (i.Op == OpJmp || i.Op == OpJz) && i.Target <= pc {
			restart[i.Target] = true
		}
	}
	numbers := make([]int, len(f.Temps))
	for id := range numbers {
		numbers[id] = id
	}
	a := available{}
	forget := func(writes map[string]bool) {
		for k := range a {
			if k.name != "" && (writes == nil || writes[""] || writes[k.name]) {
				delete(a, k)
			}
		}
	}
	for pc, i := range f.Code {
		if restart[pc] {
			a = available{}
		} else if b, ok := incoming[pc]; ok {
			if a == nil {
				a = b
			} else {
				a.intersect(b)
			}
			delete(incoming, pc)
		}
		if a == nil {
			a = available{}
		}
		var key expressionKey
		switch i.Op {
		case OpJmp, OpJz:
			if i.Target > pc && !restart[i.Target] {
				if b, ok := incoming[i.Target]; ok {
					b.intersect(a)
				} else {
					incoming[i.Target] = maps.Clone(a)
				}
			}
			if i.Op == OpJmp {
				a = nil
			}
		case OpRet:
			a = nil
		case OpCall:
			forget(m.writes[i.Name])
		case OpAsm, OpIndStore:
			forget(nil)
		case OpConst, OpParam:
			key = expressionKey{op: i.Op, value: i.Value}
		case OpConv:
			key = expressionKey{op: i.Op, x: numbers[i.X]}
		case OpAdd, OpSub, OpMul, OpAnd, OpOr, OpXor, OpShl, OpShr, OpDiv, OpMod:
			key = expressionKey{op: i.Op, x: numbers[i.X], y: numbers[i.Y]}
		case OpLoad:
			if m.safe[i.Name] {
				key = expressionKey{op: i.Op, name: i.Name}
			}
		case OpStore:
			forget(map[string]bool{i.Name: true})
		case OpLookup:
			if !i.Volatile && i.Atomic == nil {
				key = expressionKey{op: OpLookup, name: i.Name, x: numbers[i.X], wide: i.WideIndex}
			}
		case OpAStore, OpALoad:
			idx, id := i.X, i.Dst
			if i.Op == OpAStore {
				idx, id = i.Y, i.X
			}
			key = expressionKey{op: OpALoad, name: i.Name, x: numbers[idx], typ: f.Temps[id], wide: i.WideIndex}
			if i.Op == OpAStore {
				forget(map[string]bool{i.Name: true})
				a[key] = producer{numbers[id], pc}
				continue
			}
			if t, ok := a[key]; ok && matches != nil && f.Code[t.pc].Op == OpAStore {
				matches[pc] = t.pc
			}
			if !m.safe[i.Name] || i.Volatile {
				continue
			}
		}
		if key.op == OpInvalid {
			continue
		}
		key.typ = f.Temps[i.Dst]
		if t, ok := a[key]; ok {
			numbers[i.Dst] = t.id
			if replace != nil && (i.Op == OpLookup || i.Op == OpALoad || i.Op == OpMul || i.Op == OpDiv || i.Op == OpMod || i.Op == OpShl || i.Op == OpShr) {
				replace[i.Dst] = t.id
			}
		} else {
			a[key] = producer{i.Dst, pc}
		}
	}
}

// Reuse available indexed values and expensive integer operations. Remove
// dead index calculations, then restore the backend's block-local invariant.
func (p *Program) ReuseValues() (*Program, []int) {
	m := p.MemoryValues()
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	changed := false
	var pcs []int
	for j, f := range p.Funcs {
		aliases := map[int]int{}
		m.analyze(f, nil, aliases)
		if len(aliases) == 0 {
			continue
		}
		mapping := f.replaceValues(aliases, func(name string) bool { return m.safe[name] })
		if f.Name == "main" {
			pcs = mapping
		}
		q.Funcs[j] = f
		changed = true
	}
	if !changed || q.Verify() != nil {
		return p, nil
	}
	return &q, pcs
}

// Redirect uses to earlier definitions and prune dead address calculations.
func (f *Func) replaceValues(aliases map[int]int, safe func(string) bool) []int {
	code := slices.Clone(f.Code)
	used := make([]bool, len(f.Temps))
	drop := make([]bool, len(code))
	for pc := len(code) - 1; pc >= 0; pc-- {
		i := &code[pc]
		if i.definesTemp() {
			if _, ok := aliases[i.Dst]; ok {
				drop[pc] = true
				continue
			}
			if !used[i.Dst] {
				switch i.Op {
				case OpConst, OpParam, OpConv, OpAdd, OpSub, OpMul, OpAnd, OpOr, OpXor, OpShl, OpShr:
					drop[pc] = true
				case OpLoad:
					drop[pc] = !i.Volatile && i.Atomic == nil && safe(i.Name)
				}
				if drop[pc] {
					continue
				}
			}
		}
		i.Args = slices.Clone(i.Args)
		i.operands(func(id *int) {
			if v, ok := aliases[*id]; ok {
				*id = v
			}
			used[*id] = true
		})
	}
	mapping := f.filterCode(code, func(pc int, _ Inst) bool { return !drop[pc] })
	if repaired := f.RepairLifetimes(); repaired != nil {
		for pc, k := range mapping {
			mapping[pc] = repaired[k]
		}
	}
	return mapping
}
