package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"maps"
	"slices"
	"strconv"
)

type bound = ir.Bound

func fullBound(t ir.Type) bound { return 1<<(8*width(t)) - 1 }

// A bound is valid for every path, so a store can only increase it.
// Exclude addresses that may also be written indirectly or by hardware.
func scalarBounds(p *ir.Program) map[string]bound {
	return (*searchMemo)(nil).analyzeBounds(p, nil)
}
func (m *searchMemo) analyzeBounds(p *ir.Program, facts []*functionFacts) map[string]bound {
	private := map[string]bool{}
	add := func(vars []ir.Global, objects []ir.Object) {
		for _, v := range vars {
			if !v.Volatile {
				private[v.Name] = true
			}
		}
		for _, o := range objects {
			if o.Array || o.Union || p.Initial[o.Name] != nil {
				for _, s := range o.Members {
					delete(private, s)
				}
			}
		}
	}
	add(p.Globals, p.Objects)
	for name := range p.Initial {
		delete(private, name)
	}
	for _, f := range p.Funcs {
		add(f.Locals, f.Objects)
	}
	for name := range addressedObjects(p) {
		delete(private, name)
	}
	if facts != nil {
		return m.indexedBounds(facts, private)
	}
	// Start at full width, tightening through calls and stores.
	// Each round is sound on its own, even on cyclic dependencies.
	var limits map[string]bound
	for range 5 {
		next := map[string]bound{}
		for _, f := range p.Funcs {
			v := tempBounds(f, limits)
			for _, i := range f.Code {
				switch i.Op {
				case ir.OpStore:
					if private[i.Name] {
						next[i.Name] = max(next[i.Name], v[i.X])
					}
				case ir.OpCall:
					for k, id := range i.Args {
						key := boundArg(i.Name, k)
						next[key] = max(next[key], v[id])
					}
				case ir.OpRet:
					if i.X >= 0 {
						key := "#" + f.Name
						next[key] = max(next[key], v[i.X])
					}
				}
			}
		}
		if maps.Equal(limits, next) {
			break
		}
		limits = next
	}
	return limits
}

func boundArg(name string, k int) string { return "#" + name + ":" + strconv.Itoa(k) }

// These are the only facts tempBounds imports from other functions
// and global storage. Frame reuse must observe the same dependencies.
func boundInput(function string, i ir.Inst) string {
	switch i.Op {
	case ir.OpParam:
		return boundArg(function, int(i.Value))
	case ir.OpCall:
		return "#" + i.Name
	case ir.OpLoad:
		return i.Name
	}
	return ""
}

func tempBounds(f ir.Func, limits map[string]bound) []bound {
	return f.UnsignedBounds(func(i ir.Inst) (bound, bool) {
		v, ok := limits[boundInput(f.Name, i)]
		return v, ok
	})
}

// All rounds have the same producers. Intern their names once per
// candidate, including argument and result names. ID zero is the sink
// for excluded stores and means unknown on import. A known zero bound
// must remain distinguishable from an absent bound.
func (m *searchMemo) indexedBounds(facts []*functionFacts, private map[string]bool) map[string]bound {
	ids := make(map[string]int, len(private))
	var inCount, outCount int
	for _, x := range facts {
		inCount += len(x.inputs)
		outCount += len(x.outputs)
	}
	outputs := make([]int, 0, outCount)
	for _, x := range facts {
		for _, o := range x.outputs {
			id := 0
			if !o.store || private[o.name] {
				id = ids[o.name]
				if id == 0 {
					id = len(ids) + 1
					ids[o.name] = id
				}
			}
			outputs = append(outputs, id)
		}
	}
	inputs := make([]int, 0, inCount)
	for _, x := range facts {
		for _, name := range x.inputs {
			inputs = append(inputs, ids[name])
		}
	}
	var prev []bound
	next := make([]bound, len(ids)+1)
	for range 5 {
		clear(next)
		in, out := inputs, outputs
		for _, x := range facts {
			values := m.exports(x, ids, in[:len(x.inputs)], prev)
			for j, b := range values {
				id := out[j]
				next[id] = max(next[id], b)
			}
			in = in[len(x.inputs):]
			out = out[len(values):]
		}
		next[0] = 0
		if slices.Equal(next, prev) {
			break
		}
		prev, next = next, prev
		if next == nil {
			next = make([]bound, len(prev))
		}
	}
	limits := make(map[string]bound, len(ids))
	for name, id := range ids {
		limits[name] = prev[id]
	}
	return limits
}
