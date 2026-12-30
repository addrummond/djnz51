package ir

import (
	"fmt"
	"maps"
	"slices"
)

// ParseUnitVariants reuses the syntax trees when several literals reach
// the same formal, including through different forwarding functions.
func ParseUnitVariants(units []Unit, interrupts map[int]string, model MemoryModel) (*Program, *Program, error) {
	trees := readTrees(units)
	plan := &addressPlan{literalGroups: map[string][]string{}}
	p, err := compileWithPlan(trees, interrupts, false, model, plan)
	if err != nil {
		return nil, nil, err
	}
	pools := p.literalPools(plan.literalGroups)
	if len(pools) == 0 {
		return p, nil, nil
	}
	q, err := compileWithPlan(trees, interrupts, false, model, &addressPlan{literalPools: pools})
	if err != nil {
		return p, nil, nil
	}
	return p, q, nil
}

// Use disjoint groups so an unrelated format string can still drive
// table specialization. A byte displacement must also cover one-past.
func (p *Program) literalPools(groups map[string][]string) map[string]string {
	order := slices.Sorted(maps.Keys(groups))
	if len(order) == 0 {
		return nil
	}
	sizes := map[string]int{}
	for _, t := range p.Tables {
		sizes[t.Name] = len(t.Data)
	}
	slices.SortStableFunc(order, func(a, b string) int { return len(groups[b]) - len(groups[a]) })
	pools := map[string]string{}
	for _, k := range order {
		var batch []string
		size := 0
		flush := func() {
			if len(batch) > 1 {
				name := "strings." + batch[0][len("literal."):]
				for _, b := range batch {
					pools[b] = name
				}
			}
			batch = nil
			size = 0
		}
		for _, b := range groups[k] {
			if pools[b] != "" || sizes[b] == 0 || sizes[b] >= 256 {
				continue
			}
			if size+sizes[b] >= 256 {
				flush()
			}
			batch = append(batch, b)
			size += sizes[b]
		}
		flush()
	}
	return pools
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
		for pc, i := range f.Code {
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
