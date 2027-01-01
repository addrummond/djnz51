package ir

import (
	"fmt"
	"slices"
	"strings"
)

type privateScope struct {
	prefix string
	names  map[string]string
}

// Private names shadow declarations from other source files. Use a
// deterministic, unspellable key so they still participate in normal
// internal linkage, including address taking and prototype checks.
func (p *frontend) declarePrivate(id token) {
	if d, ok := p.decls[id.Text]; ok && d.pos.Source == id.Source {
		p.fail(id, "conflicting declaration of %q", id.Text)
		return
	}
	if p.private == nil {
		p.private = map[string]privateScope{}
	}
	scope := p.private[id.Source]
	if scope.names == nil {
		scope = privateScope{fmt.Sprintf("private%d.", len(p.private)+1), map[string]string{}}
		p.private[id.Source] = scope
	}
	if scope.names[id.Text] == "" {
		scope.names[id.Text] = scope.prefix + id.Text
	}
}

func (p *frontend) fileKey(id token) string {
	if key := p.private[id.Source].names[id.Text]; key != "" {
		return key
	}
	return id.Text
}

// Capture the checked bodies before specialization and reachability
// pruning. An unused copy can still be needed to verify a shared inline.
func (m *checkedModule) indexPrivate(p *Program) map[string]Func {
	bodies := make(map[string]Func)
	for _, f := range p.Funcs {
		d := m.linked[f.Name]
		if !d.static || !d.private {
			continue
		}

		// Normalize only automatic storage belonging to this frame.
		local := func(name string) string {
			if suffix, ok := strings.CutPrefix(name, "$"+f.Name+"."); ok {
				return "$" + suffix
			}
			if suffix, ok := strings.CutPrefix(name, "@"+f.Name+"."); ok {
				return "@" + suffix
			}
			return name
		}
		shape := functionShape(f, nil)
		shape.Objects = slices.Clone(shape.Objects)
		for i, o := range shape.Objects {
			shape.Objects[i].Name = local(o.Name)
			shape.Objects[i].Members = slices.Clone(o.Members)
			for j, name := range o.Members {
				shape.Objects[i].Members[j] = local(name)
			}
		}
		for i, inst := range shape.Code {
			shape.Code[i].Name = local(inst.Name)
			shape.Code[i].Bases = slices.Clone(inst.Bases)
			for j, name := range inst.Bases {
				shape.Code[i].Bases[j] = local(name)
			}
		}
		bodies[f.Name] = shape
	}
	return bodies
}

// Compare direct calls through their source identity and the transitive
// bodies they reference. Addresses of functions and static objects still
// retain their translation-unit identities.
func (m *checkedModule) comparePrivateCalls(f *Func, bodies, seen map[string]Func) {
	for i, v := range f.Code {
		if v.Op != OpCall {
			continue
		}
		body, ok := bodies[v.Name]
		if !ok {
			continue
		}
		id := m.linked[v.Name].pos
		key := id.Source + "\x00" + id.Text
		f.Code[i].Name = key
		if _, ok := seen[key]; ok {
			continue
		}

		seen[key] = Func{}
		body.Code = slices.Clone(body.Code)
		m.comparePrivateCalls(&body, bodies, seen)
		seen[key] = body
	}
}

// Copies of a private helper called by a shared inline must agree on
// pointer widths when comparing bodies. A caller in just one unit can
// require a full address. Propagate that requirement in both directions.
func (m *checkedModule) linkPrivateParameters(plan *addressPlan) {
	type parameter struct {
		source, name string
		index        int
	}
	first := map[parameter]string{}
	for _, d := range m.linked {
		if !d.private || !d.function {
			continue
		}
		for k := range d.params {
			if d.formalType(k).stored == 0 {
				continue
			}
			key := parameter{d.pos.Source, d.pos.Text, k}
			slot := formal(d.name, k)
			if other, ok := first[key]; ok {
				plan.forward(other, slot)
				plan.forward(slot, other)
			} else {
				first[key] = slot
			}
		}
	}
}
