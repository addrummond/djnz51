package ir

func (d declaration) completes(prev declaration) bool {
	return prev.incomplete && !d.incomplete ||
		prev.unspecified && !d.unspecified
}

// Keep declarations with linkage visible to the linker after block exit,
// without introducing a file-scope name. Never publish a second definition.
func (p *frontend) constrainExternal(d declaration) {
	if prev, ok := p.linked[d.name]; ok {
		if !d.compatibleWith(prev, p.anonymous) {
			p.fail(d.pos, "conflicting declaration of %q", d.name)
			return
		}
		if !d.completes(prev) {
			return
		}
	}
	d.defined, d.tentative = false, false
	p.linked[d.name] = d
}

func (p *frontend) blockExtern(attr string, d declaration) {
	if p.failed {
		return
	}
	p.constrainRAM(d, attr)
	if p.failed {
		return
	}
	id := d.pos
	_, param := p.params[id.Text]
	scope := p.scopes[len(p.scopes)-1]
	prev, exists := scope[id.Text]
	if param && len(p.scopes) == 1 || exists && (prev.name != d.name || !prev.compatible(d)) {
		p.fail(id, "conflicting block declaration of %q", id.Text)
		return
	}
	// A visible block declaration contributes to the composite type.
	// p.linked also contains declarations from scopes that have ended.
	if !exists {
		if outer, ok := p.local(id.Text); ok && outer.name == d.name && !outer.alias && !outer.enumerator {
			if !outer.compatible(d) {
				p.fail(id, "conflicting block declaration of %q", id.Text)
				return
			}
			if outer.completes(d) {
				d = outer
			}
		}
	}
	if !d.static {
		p.constrainExternal(d)
	}
	if !exists || d.completes(prev) {
		scope[id.Text] = d
	}
}

// A prototype can refine f() only if the default argument promotions
// preserve every parameter. Byte-sized pointer offsets are ABI details.
func (d declaration) defaultPromoted() bool {
	for i := range d.params {
		t := d.formalType(i).ctype
		if t.kind == cScalar && (t.source == shortInt || t.scalar.IsByte() || t.scalar == boolPointee || t.scalar == Float || t.scalar == Float24) {
			return false
		}
	}
	return true
}

func (d *declaration) copyParameters(src declaration) {
	d.unspecified = src.unspecified
	d.params = src.params
	d.parameterInfo = src.parameterInfo
	d.arrays = src.arrays
}
