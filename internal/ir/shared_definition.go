package ir

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
)

// Every definition is checked in its own lexical environment. Only the
// first contributes storage, callback edges and executable code to the link.
type sharedDefinition struct {
	tokens          []string
	unit            string
	at              token
	objects, tables int
	part            *checkedModule
	extended        bool
}

type inlineCapture struct {
	parent *checkedModule
	before checkedModule
	errors int
}

func (p *frontend) beginInline(id token, shared bool) *inlineCapture {
	prev := p.decls[id.Text]
	if prev.defined || prev.tentative || prev.static {
		p.fail(id, "duplicate or conflicting inline definition of %q", id.Text)
		return nil
	}
	m := p.module
	if m.shared == nil {
		m.shared = map[string][]sharedDefinition{}
	}
	prior := m.shared[id.Text]
	// Use the same starting ordinals for block statics and pooled strings
	// in every copy, regardless of declarations preceding the include.
	if !shared || len(prior) > 0 {
		scratch := newModule(m.model, nil)
		scratch.shared = m.shared
		if len(prior) > 0 {
			scratch.objects = slices.Clip(m.objects[:prior[0].objects])
			scratch.tables = slices.Clip(m.tables[:prior[0].tables])
		}
		scratch.anonymous, scratch.Registers = p.anonymous, m.Registers
		scratch.selectors = maps.Clone(m.selectors)
		p.module = scratch
	}
	return &inlineCapture{m, *p.module, len(*p.errors)}
}

func (p *frontend) finishInline(c *inlineCapture, d declaration, tokens []string, extended bool) {
	if p.failed || len(*p.errors) != c.errors {
		return
	}
	id := d.pos
	m, part, before := c.parent, p.module, c.before
	prior := m.shared[id.Text]
	if !d.function && d.pendingLayout() {
		p.fail(id, "inline variable requires a complete object definition")
		return
	}
	if d.table && d.tentative && !d.defined {
		p.defineTable(d, nil, "")
	}
	d.defined, d.tentative = true, false
	p.decls[id.Text] = d

	// Retain just this declaration's checked output for comparison after
	// deferred bindings have been resolved, before reachability pruning.
	piece := &checkedModule{
		model: m.model, anonymous: p.anonymous,
		objects:          part.objects[len(before.objects):],
		constants:        part.constants[len(before.constants):],
		tables:           part.tables[len(before.tables):],
		functions:        slices.Clone(part.functions[len(before.functions):]),
		targets:          part.targets[len(before.targets):],
		aliases:          part.aliases[len(before.aliases):],
		assertions:       part.assertions[len(before.assertions):],
		forwardAddresses: part.forwardAddresses[len(before.forwardAddresses):],
		Addresses:        part.Addresses[len(before.Addresses):],
		Initial:          map[string][]byte{},
		XDataLayout:      map[string]XDataLayout{},
		RAMRegions:       map[string]string{},
	}
	if len(piece.Addresses) == 0 {
		piece.Addresses = nil
	}
	for _, obj := range piece.objects {
		piece.Initial[obj.name] = part.Initial[obj.name]
		piece.XDataLayout[obj.name] = part.XDataLayout[obj.name]
		piece.RAMRegions[obj.name] = part.RAMRegions[obj.name]
	}
	for _, t := range piece.tables {
		piece.XDataLayout[t.Name] = part.XDataLayout[t.Name]
		piece.RAMRegions[t.Name] = part.RAMRegions[t.Name]
	}
	m.shared[id.Text] = append(prior, sharedDefinition{
		tokens: tokens, unit: p.unitName, at: id,
		objects: len(before.objects), tables: len(before.tables), part: piece, extended: extended,
	})
}

type definitionShape struct {
	private   map[string]Func
	body      []Func
	globals   []Global
	objects   []Object
	tables    []Table
	initial   map[string][]byte
	addresses []AddressInit
	layout    map[string]XDataLayout
	regions   map[string]string
	flows     []callbackFlow
	selectors map[string]uint64
	constants map[string]Type
	bools     map[string]bool
}

func (m *checkedModule) sharedShape(part *checkedModule, plan *addressPlan, errs *diagnostics, bodies map[string]Func) definitionShape {
	part.wide = m.wide
	p := &Program{Bools: map[string]bool{}, FarPointers: m.model.FarPointers}
	g := newCallbacks()
	scratch := &addressPlan{current: plan.current, full: map[string]bool{}}
	maps.Copy(scratch.full, plan.current)

	part.lower(p, g, scratch, errs)
	private := map[string]Func{}
	for j, f := range p.Funcs {
		p.Funcs[j] = functionShape(f, nil)
		m.comparePrivateCalls(&p.Funcs[j], bodies, private)
	}
	return definitionShape{
		private: private, body: p.Funcs, globals: p.Globals, objects: p.Objects, tables: p.Tables,
		initial: p.Initial, addresses: p.Addresses, regions: p.RAMRegions, layout: p.XDataLayout,
		flows: g.flows, selectors: g.ids, constants: p.constants, bools: p.Bools,
	}
}

func (m *checkedModule) checkShared(plan *addressPlan, errs *diagnostics, used map[string]bool, bodies map[string]Func) {
	for _, name := range slices.Sorted(maps.Keys(m.shared)) {
		defs := m.shared[name]
		// Objects must agree even when unused. Only functions
		// used by the program need matching fallback definitions.
		function := len(defs[0].part.functions) > 0
		if (used == nil && function) || (used != nil && (!function || !used[name])) {
			continue
		}
		if function {
			for _, def := range defs {
				if !def.extended {
					m.warnInline(def.at, def.unit, name, fmt.Sprintf("using shared inline function %q without a separate external definition", name))
				}
			}
		}
		if len(defs) < 2 {
			continue
		}
		first := defs[0]
		want := m.sharedShape(first.part, plan, errs, bodies)
		for _, other := range defs[1:] {
			part := other.part
			part.linked, part.assertHandler = m.linked, m.assertHandler
			part.bindRecordAddresses()
			part.bindAssertions(errs)
			got := m.sharedShape(part, plan, errs, bodies)
			sameTokens := slices.Equal(first.tokens, other.tokens)
			if !sameTokens || !reflect.DeepEqual(got, want) {
				detail := "body or referenced storage differs"
				if !reflect.DeepEqual(got.initial, want.initial) || !reflect.DeepEqual(got.tables, want.tables) || !reflect.DeepEqual(got.addresses, want.addresses) {
					detail = "initializer differs"
				} else if !sameTokens {
					detail = "definition tokens differ"
				}
				errs.report(other.at, "inconsistent inline definition of %q in %s: %s", name, other.unit, detail)
				errs.report(first.at, "first inline definition of %q in %s", name, first.unit)
				break
			}
		}
	}
}
