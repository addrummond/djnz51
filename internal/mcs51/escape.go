package mcs51

import "github.com/addrummond/djnz51/internal/ir"

// A callee may read and write through a borrowed pointer, but must not
// retain or otherwise observe its address. Work back from unsafe uses,
// including returns, comparisons, inline assembly and stores outside the
// private frame. Follow every definition of a local across branches.
type captureSummary struct {
	temps  []bool
	params []bool
}

type captures struct {
	funcs     map[string]*ir.Func
	private   map[string]string
	summaries map[string]captureSummary
}

func pointerCaptures(p *ir.Program) *captures {
	c := &captures{map[string]*ir.Func{}, p.PrivateScalars(), map[string]captureSummary{}}
	for j := range p.Funcs {
		f := &p.Funcs[j]
		c.funcs[f.Name] = f
	}
	return c
}

func (c *captures) summary(name string) captureSummary {
	if s, ok := c.summaries[name]; ok {
		return s
	}
	f := c.funcs[name]
	// Recursion is expanded before placement. An unresolved edge or
	// unexpected cycle has no proven noncapturing parameters.
	if f == nil {
		return captureSummary{}
	}
	c.summaries[name] = captureSummary{}
	s := captureSummary{make([]bool, len(f.Temps)), make([]bool, len(f.Params))}
	writes := map[string][]int{}
	defs := make([]int, len(f.Temps))
	var work []int
	mark := func(id int) {
		if !s.temps[id] {
			s.temps[id] = true
			work = append(work, id)
		}
	}
	for pc, i := range f.Code {
		switch i.Op {
		case ir.OpParam, ir.OpLoad, ir.OpAdd, ir.OpSub, ir.OpConv:
			defs[i.Dst] = pc + 1
		case ir.OpIndLoad: // Only the pointed-to value flows to the result.
		case ir.OpIndStore:
			mark(i.X)
		case ir.OpStore:
			if c.private[i.Name] == name {
				writes[i.Name] = append(writes[i.Name], i.X)
			} else {
				mark(i.X)
			}
		case ir.OpCall:
			for k, id := range i.Args {
				if c.retains(i.Name, k) {
					mark(id)
				}
			}
		default:
			operands(i, mark)
		}
	}
	for len(work) > 0 {
		id := work[len(work)-1]
		work = work[:len(work)-1]
		if defs[id] == 0 {
			continue
		}
		i := f.Code[defs[id]-1]
		switch i.Op {
		case ir.OpParam:
			s.params[i.Value] = true
		case ir.OpLoad:
			for _, v := range writes[i.Name] {
				mark(v)
			}
		default:
			operands(i, mark)
		}
	}
	c.summaries[name] = s
	return s
}

func (c *captures) retains(name string, k int) bool {
	params := c.summary(name).params
	return k >= len(params) || params[k]
}

// Specialized parameters can be offsets, or even disappear altogether.
// Charge direct references in a descendant to every call that can reach
// it. A callee that lets the address escape requires the full activation.
func (o overlays) descendantUses(f ir.Func, uses map[string]*lifetime, c *captures) {
	for _, i := range f.Code {
		v := uses[i.Name]
		if v == nil || v.owner == f.Name {
			continue
		}
		sites := o.graph.sitesFor(v.owner)[f.Name]
		if len(sites) == 0 || i.Op == ir.OpAddr && c.summary(f.Name).temps[i.Dst] {
			v.exposed = true
			continue
		}
		v.touches = append(v.touches, sites...)
	}
}
