package mcs51

import (
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// Nonrecursive calls have only one live activation of any given local.
// Move the largest eligible group to the global placement solver. The
// initialization instructions stay in the function at the declaration.
func spillLocals(p *ir.Program) *ir.Program {
	return spillGroup(p, false)
}

// Parameter copies can share storage with other objects once ordinary
// spills run out. Prefer callers: releasing an incoming slot there can
// shorten the whole path, even when the function itself needs every byte.
func spillGroup(p *ir.Program, inputs bool) *ir.Program {
	best, bytes := -1, 0
	caller := false
	var spill map[string]bool
	for j, f := range p.Funcs {
		candidates, n := spillSet(f, inputs)
		if n == 0 {
			continue
		}
		calls := inputs && slices.ContainsFunc(f.Code, func(i ir.Inst) bool { return i.Op == ir.OpCall })
		if calls && !caller || calls == caller && n > bytes {
			caller = calls
			best, bytes, spill = j, n, candidates
		}
	}
	if best < 0 {
		return nil
	}
	return liftLocals(p, map[int]map[string]bool{best: spill})
}

func liftLocals(p *ir.Program, selected map[int]map[string]bool) *ir.Program {
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	q.Globals = slices.Clone(p.Globals)
	q.Objects = slices.Clone(p.Objects)
	for best := range p.Funcs {
		spill := selected[best]
		if len(spill) == 0 {
			continue
		}
		f := &q.Funcs[best]
		f.Objects = nil
		for _, o := range p.Funcs[best].Objects {
			if spill[o.Members[0]] {
				q.Objects = append(q.Objects, o)
			} else {
				f.Objects = append(f.Objects, o)
			}
		}
		f.Locals = nil
		for _, l := range p.Funcs[best].Locals {
			if spill[l.Name] {
				q.Globals = append(q.Globals, l)
			} else {
				f.Locals = append(f.Locals, l)
			}
		}
	}
	return &q
}

// Move aggregates as a unit, preserving member aliases and volatile
// accesses. Placement uses the original function to recover lifetimes.
// Keep volatile scalars (including atomic flags) in the frame.
func spillCandidates(f ir.Func) (map[string]bool, int) {
	return spillSet(f, false)
}

func spillSet(f ir.Func, inputs bool) (map[string]bool, int) {
	if f.SharedFrame {
		return nil, 0
	}
	spill := make(map[string]bool, len(f.Locals))
	n := 0
	for _, o := range f.Objects {
		eligible := !inputs && !slices.ContainsFunc(o.Members, func(name string) bool {
			return strings.HasPrefix(name, "$")
		})
		for _, name := range o.Members {
			spill[name] = eligible
		}
		if eligible {
			n += o.Size
		}
	}
	for _, l := range f.Locals {
		if _, grouped := spill[l.Name]; !grouped && !l.Volatile && strings.HasPrefix(l.Name, "$") == inputs {
			spill[l.Name] = true
			n += width(l.Type)
		}
	}
	return spill, n
}

func stackFits(m Map) bool {
	if m.StackBase == 0 {
		return m.RAM+m.Stack <= 128
	}
	loc := m.Placement.Locations["#stack"]
	return m.RAM <= 128 && loc.Space == place.IDATA && loc.Address == m.StackBase && m.StackBase >= 128 && m.StackBase+m.Stack <= 256
}
