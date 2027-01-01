package ir

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

type readerGroup struct {
	bases, functions []string
	loop, escapes    bool
}

// Inspect the formal before specialization replaces it with a concrete
// base. A backwards branch must enclose a byte read through that formal.
func inspectReader(f Func, key string) *readerGroup {
	g := new(readerGroup)
	last := -1
	for pc, i := range f.Code {
		switch i.Op {
		case OpALoad:
			if i.Name == key && f.Temps[i.Dst].IsByte() {
				last = pc
			}
		case OpJz, OpJmp:
			if i.Target <= last {
				g.loop = true
			}
		case OpAddr, OpAStore:
			if i.Name == key {
				g.escapes = true
			}
		}
	}
	return g
}

// ReaderCost estimates machine-code bytes for one fully peeled reader
// and its original loop under the same placement strategy.
type ReaderCost struct{ Loop, Expanded int }

func (g *readerGroup) cheaperExpanded(costs map[string]ReaderCost) bool {
	// The smallest original body is a conservative proxy for one shared loop.
	shared, expanded := 0, 0
	for _, name := range g.functions {
		cost, ok := costs[name]
		if !ok || cost.Loop <= 0 {
			return false
		}
		if shared == 0 || cost.Loop < shared {
			shared = cost.Loop
		}
		expanded += cost.Expanded
	}
	return expanded < shared
}

// Choose one representation for the whole group. A full address shares
// the reader even when the one-past offset cannot fit in one byte.
func (p *Program) readerLayout(groups map[string]*readerGroup, model MemoryModel) *addressPlan {
	plan := &addressPlan{full: map[string]bool{}, literalPools: map[string]string{}}
	sizes := map[string]int{}
	for _, t := range p.Tables {
		sizes[t.Name] = len(t.Data)
	}
	blocked := map[string]bool{}
	for _, g := range groups {
		if g.escapes {
			for _, b := range g.bases {
				blocked[b] = true
			}
		}
	}
	var pooled []*readerGroup
	candidates := map[string]bool{}
	order := slices.Sorted(maps.Keys(groups))
	slices.SortStableFunc(order, func(a, b string) int { return len(groups[b].bases) - len(groups[a].bases) })
	for _, k := range order {
		g := groups[k]
		if !g.loop || g.escapes || len(g.bases) < 2 {
			continue
		}
		total := 0
		literals, code := true, true
		for _, b := range g.bases {
			code = code && sizes[b] > 0
			literals = literals && strings.HasPrefix(b, "literal.") && !blocked[b] && plan.literalPools[b] == ""
			total += sizes[b]
		}
		if !code {
			continue
		}
		if !literals || total > 255 {
			plan.full[k] = true
			continue
		}
		pooled = append(pooled, g)
		for _, f := range g.functions {
			candidates[f] = true
		}
		name := "strings." + strings.TrimPrefix(g.bases[0], "literal.")
		for _, b := range g.bases {
			plan.literalPools[b] = name
		}
	}
	if len(candidates) > 0 && model.ReaderCosts != nil {
		costs := model.ReaderCosts(p, candidates)
		for _, g := range pooled {
			if g.cheaperExpanded(costs) {
				for _, b := range g.bases {
					delete(plan.literalPools, b)
				}
			}
		}
	}
	return plan
}

// Rebase only direct literal arguments. Formal-to-formal calls inherit
// the adjusted offset through normal pointer resolution. Reject any
// other reference so an observable address cannot be left behind.
func (p *Program) poolLiteralArguments(pools map[string]string) error {
	offsets := map[string]int{}
	indexes := map[string]int{}
	var tables []Table
	for _, t := range p.Tables {
		name := pools[t.Name]
		if name == "" {
			tables = append(tables, t)
			continue
		}
		j, ok := indexes[name]
		if !ok {
			j = len(tables)
			indexes[name] = j
			tables = append(tables, Table{Name: name})
		}
		offsets[t.Name] = len(tables[j].Data)
		tables[j].Data = append(tables[j].Data, t.Data...)
	}
	for _, a := range p.Addresses {
		if pools[a.Base] != "" || pools[a.Destination] != "" {
			return fmt.Errorf("literal has relocation")
		}
	}
	for _, f := range p.Funcs {
		defs := map[int]int{}
		uses := make([]int, len(f.Temps))
		for pc := range f.Code {
			i := &f.Code[pc]
			if pools[i.Name] != "" {
				return fmt.Errorf("literal has non-call use")
			}
			if i.Op == OpConst && i.Value == 0 {
				defs[i.Dst] = pc
			}
			i.operands(func(x *int) { uses[*x]++ })
		}
		for _, i := range f.Code {
			for j, b := range i.Bases {
				if name := pools[b]; name != "" {
					if j >= len(i.Args) {
						return fmt.Errorf("literal lacks offset")
					}
					x := i.Args[j]
					pc, ok := defs[x]
					if !ok || uses[x] != 1 || f.Temps[x] != Byte {
						return fmt.Errorf("literal has nontrivial offset")
					}
					f.Code[pc].Value = uint64(offsets[b])
					i.Bases[j] = name
				}
			}
		}
	}
	p.Tables = tables
	return nil
}
