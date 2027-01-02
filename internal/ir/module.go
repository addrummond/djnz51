package ir

import (
	"fmt"
	"maps"
	"slices"
)

type inlineKey struct{ unit, name string }

// The checker owns symbolic definitions, initial values and linkage
// constraints. Only a successful check publishes storage or executable edges.
type checkedModule struct {
	warnings     []string
	initializers map[evalCell]*MetadataSource
	// After ordinary C linkage is known, select only inline bodies with
	// no external definition as candidates for one shared implementation.
	inlineBodies       map[inlineKey]bool
	functionUses       map[string]bool
	fallback           map[inlineKey]bool
	shared             map[string][]sharedDefinition
	stdio              map[string]declaration
	assertHandler      *declaration
	assertions         []*checkedExpr
	tls                map[string]bool
	model              MemoryModel
	linked             map[string]declaration
	anonymous          anonymousRecords
	hot                map[string]int
	files              map[string]string
	objects, constants []declaration
	functions          []checkedFunction
	records            []structParam
	targets            []staticTarget
	selectors          map[string]uint64
	aliases            [][2]string
	full               []string
	wide               map[string]bool
	tables             []Table
	Addresses          []AddressInit
	forwardAddresses   []*checkedRecord
	Initial            map[string][]byte
	FixedCode          map[string]CodeRange
	XDataLayout        map[string]XDataLayout
	RAMRegions         map[string]string
	Registers          map[string]Register
	Interrupts         map[int]string
	IRQPriorities      map[int]int
	FirmwareIRQs       bool
}

type staticTarget struct {
	fn  *declaration
	dst string
	at  token
}
type checkedFunction struct {
	signature        declaration
	parameterNames   []string
	entry            checkedAction
	body             *checkedStatement
	end              token
	lines            map[int]string
	nextLocal, depth int
	inline           bool
	reservations     map[string]reservation
}

func newModule(model MemoryModel, interrupts map[int]string) *checkedModule {
	return &checkedModule{model: model, linked: map[string]declaration{}, anonymous: anonymousRecords{}, hot: map[string]int{}, files: map[string]string{}, Interrupts: maps.Clone(interrupts)}
}

func (p *frontend) planObject(d declaration) {
	// XCH A,@R0 requires the whole containing object in internal RAM.
	if d.atomic == atomicFlag || slices.ContainsFunc(d.fields, func(f field) bool { return f.slot != nil && f.slot.atomic == atomicFlag }) {
		p.constrainRAM(d, "data")
	}
	p.module.objects = append(p.module.objects, d)
}

func (m *checkedModule) staticTarget(fn *declaration, dst string, at token) uint64 {
	if m.selectors == nil {
		m.selectors = map[string]uint64{}
	}
	if m.selectors[fn.name] == 0 {
		m.selectors[fn.name] = uint64(len(m.selectors) + 1)
	}
	m.targets = append(m.targets, staticTarget{fn, dst, at})
	return m.selectors[fn.name]
}

func (m *checkedModule) checkUnit(u syntaxUnit, k int, multiple, runtime bool, fullParams map[string]bool, errs *diagnostics) {
	file := ""
	if u.name != "" {
		file = u.name + ":"
	}
	p := frontend{index: u.index, functionUses: m.functionUses, unitName: u.name, module: m, phaseContext: phaseContext{model: m.model, errors: errs}, linked: m.linked, anonymous: m.anonymous, fullParams: fullParams, decls: map[string]declaration{}, tags: map[string][]field{}, enumTags: []map[string]*enumTag{{}}}
	if runtime {
		p.decls["__fp_word48"] = declaration{alias: true, typ: Uint48}
	}
	if multiple {
		p.prefix = fmt.Sprintf("u%d.", k)
	}
	first := len(m.functions)
	*errs = append(*errs, u.errors[:min(len(u.errors), maxDiagnostics-len(*errs))]...)
	p.visitUnit(u.tree, m.hot)
	p.completeTentatives()
	if p.index != nil {
		for _, d := range p.decls {
			p.indexDeclaration(d)
		}
		for name, r := range m.Registers {
			if d, ok := p.decls[name]; ok {
				b := p.index.Declarations[d.pos]
				b.Register = &r
				p.index.Declarations[d.pos] = b
			}
		}
	}
	// The final declaration controls external inline linkage.
	kept := slices.DeleteFunc(m.functions[first:], func(f checkedFunction) bool {
		name := f.signature.name
		omit := !f.signature.static && p.decls[name].inlineOnly
		if omit && m.fallback == nil && !runtime {
			if m.inlineBodies == nil {
				m.inlineBodies = map[inlineKey]bool{}
			}
			m.inlineBodies[inlineKey{p.prefix, name}] = true
		}
		return omit
	})
	m.functions = m.functions[:first+len(kept)]
	for _, d := range p.decls {
		if d.inlineOnly {
			d.defined = false
		}
		if d.alias || d.enumerator {
			continue
		}
		if prev, ok := m.linked[d.name]; !ok || d.defined || d.tentative || d.completes(prev) {
			m.linked[d.name] = d
			m.files[d.name] = file
		}
	}
}

// A record can be split into member slots or kept in a single
// block. Resolve early address expressions and relocations only once
// the defining translation unit has chosen that layout.
func (m *checkedModule) bindRecordAddresses() {
	if len(m.forwardAddresses) == 0 {
		return
	}
	for _, ref := range m.forwardAddresses {
		if d, ok := m.linked[ref.object.name]; ok && !incompleteFields(d.fields) {
			ref.object.fields = d.fields
		}
	}
	for i := range m.Addresses {
		a := &m.Addresses[i]
		if d, ok := m.linked[a.Base]; ok && d.tag != "" && !d.function {
			a.Base = d.storageBase()
		}
	}
}

// Each lowering environment starts without a source namespace.
func (m *checkedModule) lower(prog *Program, callbacks *callbackGraph, plan *addressPlan, errs *diagnostics) {
	prog.XDataLayout = m.XDataLayout
	prog.FixedCode, prog.RAMRegions, prog.Registers = m.FixedCode, m.RAMRegions, m.Registers
	prog.Interrupts, prog.IRQPriorities, prog.FirmwareIRQs = m.Interrupts, m.IRQPriorities, m.FirmwareIRQs
	prog.Initial, prog.Addresses = m.Initial, m.Addresses
	if m.initializers != nil {
		prog.initializers = m.initializers
	}
	prog.Tables = append(prog.Tables, m.tables...)
	p := lowerer{phaseContext: phaseContext{model: m.model, errors: errs}, program: prog, callbacks: callbacks, addresses: plan, wide: m.wide}
	for _, base := range m.full {
		plan.require(base)
	}
	for _, s := range m.records {
		callbacks.recordSlots(s, m.anonymous)
	}
	for _, a := range m.aliases {
		callbacks.alias("", a[0], a[1])
	}
	for _, t := range m.targets {
		p.registerTarget(*t.fn, t.dst, "", t.at)
	}
	for _, d := range m.constants {
		prog.markConstant(d)
	}
	for _, d := range m.objects {
		p.defineObject(d)
	}
	for _, f := range m.functions {
		if len(*errs) >= maxDiagnostics {
			return
		}
		q := p
		q.lowerFunction(f)
	}
}
