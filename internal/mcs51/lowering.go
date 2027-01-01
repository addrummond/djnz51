package mcs51

import (
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// Frame allocations live inside one selection plan. The slots identify
// the absolute frame, leaf status and imported bounds. Check the remaining
// physical operands against this candidate before reusing a function.
type loweredBody struct {
	nodes              []node
	bindings           []lowerBinding
	calls              []lowerCall
	deferred           bool
	sb1, extended, far bool
}

type lowerBinding struct {
	name string
	loc  place.Location
	data int
}

type lowerCall struct {
	name     string
	params   []int
	borrowed [ir.MaxParams]bool
}

func (b *loweredBody) matches(a *Asm, m Map, data map[string]int, frames map[string]frame, borrowed borrowedParams) bool {
	if b.sb1 != a.sb1 || b.extended != a.extended || b.far != a.far {
		return false
	}
	for _, v := range b.bindings {
		if m.Locations[v.name] != v.loc || data[v.name] != v.data {
			return false
		}
	}
	for _, v := range b.calls {
		if borrowed[v.name] != v.borrowed || !slices.Equal(frames[v.name].params, v.params) {
			return false
		}
	}
	return true
}

func lowerFunction(a *Asm, f ir.Func, m Map, data map[string]int, frames map[string]frame, p plan, spaces map[int]spaceMask, borrowed borrowedParams, x *functionFacts) bool {
	// The initial register forms depend only on the bound operands.
	// Cache them with this body. Forwarding, liveness and promotion
	// still see the assembled program and its current callers.
	emit := func() bool {
		start := len(a.nodes)
		deferred := lower(a, f, m, data, frames, p, spaces, borrowed)
		shortenRegisters(a.nodes[start:])
		return deferred
	}
	slots := frames[f.Name].slots
	// Leave pointer provenance, interrupt prologues, shift accounting and
	// listing sidecars to the full emitter. Small functions rarely repay
	// a second lookup. Cap the size of a single retained instruction slice.
	if p.frames == nil || p.frames.owner == nil || x == nil || len(slots) == 0 || len(f.Code) < 4 || len(f.Code) > 256 || len(spaces) != 0 || m.Scheduler != nil || x.dynamicEmission {
		return emit()
	}
	for _, irq := range m.Interrupts {
		if irq.FirmwareManaged && irq.Handler == f.Name {
			return emit()
		}
	}
	key := &slots[0]
	c := p.frames
	if cached, ok := c.lowered.Load(key); ok {
		b := cached.(*loweredBody)
		if !b.matches(a, m, data, frames, borrowed) {
			return emit()
		}
		if c.owner.stats != nil {
			c.owner.stats.loweringHits.Add(1)
		}
		a.nodes = append(a.nodes, b.nodes...)
		return b.deferred
	}
	start := len(a.nodes)
	deferred := emit()
	cost := int64((len(a.nodes)-start)*(nodeBytes+24) + len(x.names)*48 + len(x.calls)*64 + 256)
	if c.owner.planBudget.admit(&c.owner.plans, cost, 192<<20) {
		b := &loweredBody{nodes: slices.Clone(a.nodes[start:]), deferred: deferred, sb1: a.sb1, extended: a.extended, far: a.far}
		b.bindings = make([]lowerBinding, len(x.names))
		for j, name := range x.names {
			b.bindings[j] = lowerBinding{name, m.Locations[name], data[name]}
		}
		for _, name := range x.calls {
			b.calls = append(b.calls, lowerCall{name, frames[name].params, borrowed[name]})
		}
		c.lowered.LoadOrStore(key, b)
	}
	return deferred
}
