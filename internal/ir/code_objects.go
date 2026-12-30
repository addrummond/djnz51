package ir

import "slices"

func (d declaration) codeEligible() bool {
	return !d.threadLocal && d.readOnly && !d.volatile && d.atomic == 0 && !slices.ContainsFunc(d.fields, func(f field) bool { return f.volatile })
}

// Resolve direct reads before soft-float lowering so even a conversion
// of an extern constant can fold without pulling in a runtime helper.
// Keep the object itself for address uses and ordinary CODE placement.
func (m *checkedModule) scalarConstants() map[string]uint64 {
	var values map[string]uint64
	for _, d := range m.objects {
		if !d.codeEligible() || d.length != 0 || d.tag != "" || d.stored != 0 || d.callback != nil ||
			m.FixedCode[d.name].Size != 0 || m.RAMRegions[d.name] != "" {
			continue
		}
		// All-zero initializers have no entry in Initial.
		data := m.Initial[d.name]
		if data != nil && len(data) != d.typ.Width() {
			continue
		}
		if values == nil {
			values = make(map[string]uint64)
		}
		values[d.name] = tableValue(data, 0, len(data))
	}
	for _, r := range m.Addresses {
		delete(values, r.Destination)
	}
	return values
}

func (p *Program) propagateScalars(values map[string]uint64) {
	if len(values) == 0 {
		return
	}
	for _, f := range p.Funcs {
		for pc, i := range f.Code {
			if i.Op != OpLoad || i.Volatile {
				continue
			}
			if v, ok := values[i.Name]; ok {
				i.Op, i.Name, i.Value = OpConst, "", v
				f.Code[pc] = i
			}
		}
	}
}

func (p *Program) markConstant(d declaration) {
	if p.constants == nil {
		p.constants = map[string]Type{}
	}
	p.constants[d.name] = d.typ
}

// Byte tables (including strings) have a dedicated initializer frontend.
// A RAM constraint can come from a different unit than the definition.
func (p *Program) pinTables() {
	if len(p.RAMRegions) == 0 {
		return
	}
	p.Tables = slices.DeleteFunc(p.Tables, func(t Table) bool {
		if p.RAMRegions[t.Name] == "" {
			return false
		}
		p.Globals = append(p.Globals, Global{Name: t.Name, Type: p.constants[t.Name]})
		p.Objects = append(p.Objects, Object{Name: t.Name, Members: []string{t.Name}, Array: true, Size: len(t.Data)})
		if p.Initial == nil {
			p.Initial = map[string][]byte{}
		}
		p.Initial[t.Name] = t.Data
		return true
	})
	for j := range p.Funcs {
		for k := range p.Funcs[j].Code {
			i := &p.Funcs[j].Code[k]
			if i.Op == OpLookup && p.RAMRegions[i.Name] != "" {
				i.Op = OpALoad
			}
		}
	}
}

// RAM initializers are roots. A CODE initializer keeps its targets
// alive only if the containing table survives constant folding.
func (p *Program) retainTables(used map[string]bool) {
	if len(p.Addresses) != 0 {
		for changed := true; changed; {
			changed = false
			for _, r := range p.Addresses {
				if (p.Initial[r.Destination] != nil || used[r.Destination]) && !used[r.Base] {
					used[r.Base] = true
					changed = true
				}
			}
		}
		p.Addresses = slices.DeleteFunc(slices.Clone(p.Addresses), func(r AddressInit) bool {
			return p.Initial[r.Destination] == nil && !used[r.Destination]
		})
	}
	p.Tables = slices.DeleteFunc(slices.Clone(p.Tables), func(t Table) bool { return !used[t.Name] })
}

type codePart struct {
	name   string
	offset int
}

// Selector analysis and constant placement must agree on the byte
// offset of each scalarized member in its initializer.
func (o Object) constantParts(parts map[string]codePart, width map[string]int) {
	offset := 0
	for _, m := range o.Members {
		parts[m] = codePart{o.Name, offset}
		if !o.Union {
			offset += width[m]
		}
	}
}

// After pointer specialization, even accesses via formal parameters name
// the actual object. Keep one contiguous image per object, with the same
// offsets and packed fields as the RAM initializer.
func (p *Program) placeConstants() {
	if len(p.constants) == 0 {
		return
	}
	parts := map[string]codePart{}
	data := map[string][]byte{}
	width := map[string]int{}
	for _, g := range p.Globals {
		width[g.Name] = g.Type.Width()
	}
	add := func(name string, size int) bool {
		if _, ok := p.constants[name]; !ok || p.RAMRegions[name] != "" || size <= 0 || size > maxCodeObject {
			return false
		}
		b := p.Initial[name]
		if b == nil {
			b = make([]byte, size)
		}
		data[name] = b
		p.Tables = append(p.Tables, Table{name, b})
		delete(p.Initial, name)
		return true
	}
	p.Objects = slices.DeleteFunc(p.Objects, func(o Object) bool {
		if !add(o.Name, o.Size) {
			return false
		}
		o.constantParts(parts, width)
		return true
	})
	p.Globals = slices.DeleteFunc(p.Globals, func(g Global) bool {
		if _, ok := parts[g.Name]; !ok {
			if !add(g.Name, width[g.Name]) {
				return false
			}
			parts[g.Name] = codePart{g.Name, 0}
		}
		delete(p.ImplicitVolatile, g.Name)
		delete(p.Bools, g.Name)
		return true
	})
	relocated := map[string]bool{}
	for name := range p.FixedCode {
		relocated[name] = true
	}
	for k := range p.Addresses {
		r := &p.Addresses[k]
		if m, ok := parts[r.Base]; ok {
			r.Base = m.name
			r.Addend += m.offset
		}
		relocated[r.Destination] = true
	}
	for j := range p.Funcs {
		f := &p.Funcs[j]
		if !slices.ContainsFunc(f.Code, func(i Inst) bool { return parts[i.Name].name != "" }) {
			continue
		}
		f.lowerCodeObjects(parts, data, relocated)
	}
}

// Direct scalar loads can disappear completely. Relocatable fields and
// indexed reads need a lookup. An address of a named member must retain
// its displacement when the member name is replaced by the table label.
func (f *Func) lowerCodeObjects(parts map[string]codePart, data map[string][]byte, relocated map[string]bool) {
	targets := make([]int, len(f.Code))
	code := make([]Inst, 0, len(f.Code))
	for pc, i := range f.Code {
		targets[pc] = len(code)
		m, ok := parts[i.Name]
		if !ok {
			code = append(code, i)
			continue
		}

		temp := func(t Type, op Operation, x, y int, v int) int {
			id := len(f.Temps)
			f.Temps = append(f.Temps, t)
			code = append(code, Inst{Op: op, Dst: id, X: x, Y: y, Value: uint64(v), Line: i.Line, Origin: i.Origin})
			return id
		}
		i.Name = m.name
		switch i.Op {
		case OpLoad:
			if !relocated[m.name] {
				i.Op, i.Name = OpConst, ""
				i.Value = tableValue(data[m.name], m.offset, f.Temps[i.Dst].Width())
			} else {
				i.Op = OpLookup
				i.X = temp(Int, OpConst, 0, 0, m.offset)
			}
		case OpALoad:
			i.Op = OpLookup
		case OpAddr:
			if m.offset != 0 {
				x := temp(Uint, OpConv, i.X, 0, 0)
				off := temp(Uint, OpConst, 0, 0, m.offset)
				i.X = temp(Uint, OpAdd, x, off, 0)
				i.WideIndex = i.WideIndex || len(data[m.name]) > 256
				if !i.WideIndex {
					i.X = temp(Byte, OpConv, i.X, 0, 0)
				}
			}
		}
		code = append(code, i)
	}
	for k, i := range code {
		if i.Op == OpJmp || i.Op == OpJz {
			code[k].Target = targets[i.Target]
		}
	}
	f.Code = code
}

func tableValue(data []byte, offset, width int) uint64 {
	var v uint64
	for j, b := range data[offset : offset+width] {
		v |= uint64(b) << (8 * j)
	}
	return v
}

// Use the definition's size after resolving externs and specialized bases.
// Byte demand analysis can still prove that a particular index is narrow.
func (p *Program) widenIndexes() {
	large := map[string]bool{}
	addObjects := func(objects []Object) {
		for _, o := range objects {
			if o.Array && o.Size > 256 {
				large[o.Name] = true
			}
		}
	}
	addObjects(p.Objects)
	for _, f := range p.Funcs {
		addObjects(f.Objects)
	}
	for _, t := range p.Tables {
		if len(t.Data) > 256 {
			large[t.Name] = true
		}
	}
	if len(large) == 0 {
		return
	}
	for _, f := range p.Funcs {
		for pc, i := range f.Code {
			if (i.Op == OpLookup || i.Op == OpALoad || i.Op == OpAStore) && large[i.Name] {
				f.Code[pc].WideIndex = true
			}
		}
	}
}

// Fixed CODE is supplied by the device programmer. Use the ordinary
// constant layout for types and offsets, but never evaluate its contents.
func (p *frontend) bindFixedCode(d declaration, address int) bool {
	r := CodeRange{address, d.objectSize()}
	if r.Size <= 0 || r.Address+r.Size > maxCodeObject {
		p.fail(d.pos, "code_at range outside CODE")
		return false
	}
	if d.defined && !d.fixedCode || d.tentative {
		p.fail(d.pos, "duplicate definition of %q", d.pos.Text)
		return false
	}
	for name, b := range p.module.FixedCode {
		if name == d.name && b == r {
			return true
		}
		if name == d.name || r.Address < b.Address+b.Size && b.Address < r.Address+r.Size {
			p.fail(d.pos, "conflicting code_at placement with %s", name)
			return false
		}
	}
	if p.module.FixedCode == nil {
		p.module.FixedCode = map[string]CodeRange{}
	}
	p.module.FixedCode[d.name] = r
	if d.table {
		p.module.tables = append(p.module.tables, Table{d.name, make([]byte, r.Size)})
	} else {
		p.planObject(d)
	}
	return true
}

// promoteTables runs after whole-program pointer specialization. Only
// indexed reads are admissible. An address stored in another initializer
// can escape even if no function explicitly takes that address.
func (p *Program) promoteTables(tls map[string]bool, keepRAM, threadOwners map[string]string) {
	candidates := map[string]Type{}
	for _, g := range p.Globals {
		// Sharing between threads alone does not require writable storage.
		// Explicit volatile and atomic declarations always stay in RAM.
		if g.Volatile && !p.ImplicitVolatile[g.Name] {
			continue
		}
		if keepRAM[g.Name] == "" && !tls[g.Name] &&
			p.RAMRegions[g.Name] == "" && p.Initial[g.Name] != nil {
			candidates[g.Name] = g.Type
		}
	}
	if len(candidates) == 0 {
		return
	}
	for _, a := range p.Addresses {
		delete(candidates, a.Base)
	}
	read := map[string]bool{}
	for _, f := range p.Funcs {
		// Preserve implicit volatility for anything shared with an ISR.
		root := threadOwners[f.Name]
		thread := root == "main" || slices.Contains(p.ThreadRoots, root)
		for _, i := range f.Code {
			if i.Op == OpALoad && !i.Volatile && i.Atomic == nil && (thread || !p.ImplicitVolatile[i.Name]) {
				read[i.Name] = true
			} else {
				delete(candidates, i.Name)
			}
			for _, base := range i.Bases {
				delete(candidates, base)
			}
		}
	}
	for _, o := range p.Objects {
		if t, ok := candidates[o.Name]; ok && read[o.Name] && o.Array && len(o.RecordTypes) == 0 && len(p.Initial[o.Name]) == o.Size {
			p.markConstant(declaration{name: o.Name, typ: t})
		}
	}
}
