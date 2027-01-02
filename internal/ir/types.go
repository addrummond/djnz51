package ir

// Typedef names, enumerators and ordinary objects share the same lexical
// namespace. A parameter hides a file-scope type until a block shadows it.
func (p *frontend) lookup(t token) (declaration, bool) {
	d, ok := p.lookupName(t)
	if p.inlineWarningName != "" && ok && d.static && p.decls[p.fileKey(t)].name == d.name {
		p.inlineDiagnostics.warnInline(t, p.unitName, p.inlineWarningName, "C11 forbids references to identifiers with internal linkage in an external-linkage inline definition")
	}
	if p.functionUses != nil && ok && d.function && !d.alias && !d.static {
		p.functionUses[d.name] = true
	}
	return d, ok
}

func (p *frontend) lookupName(t token) (declaration, bool) {
	if p.prototype {
		if owner, _ := p.parameter(t.Text); owner != nil {
			return declaration{}, false
		}
	}
	if d, ok := p.local(t.Text); ok {
		return p.completed(d), true
	}
	if _, ok := p.params[t.Text]; ok {
		return declaration{}, false
	}
	// The implicit static array uses the source spelling even for names
	// qualified with a translation-unit prefix during linking.
	if t.Text == "__func__" && len(p.scopes) > 0 && p.signature.function {
		return p.functionName(t), true
	}
	d, ok := p.decls[p.fileKey(t)]
	return p.completed(d), ok
}

func (p *frontend) typedefName(t token) (declaration, bool) {
	if t.Text == "__func__" {
		return declaration{}, false
	}
	d, ok := p.lookupName(t)
	return d, ok && d.alias
}

func (p *frontend) registerType(id token, d declaration) {
	d.alias = true
	if id.Text == "atomic_flag" && d.atomic != 0 && d.typ == Byte {
		d.atomic = atomicFlag
	}
	if id.Text == "__djnz51_va_list" && (d.typ == Uint || d.typ == p.pointerType()) && d.callback == nil && d.tag == "" {
		d.vaList = true
		d.typ = p.pointerType()
		d.ctype = &sourceType{scalar: d.typ, vaList: true}
	}
	p.bindConstantOrAlias(id, d)
}

func (p *frontend) bindConstantOrAlias(id token, d declaration) {
	if p.failed {
		return
	}
	if len(p.scopes) == 0 && p.private[id.Source].names[id.Text] != "" {
		p.fail(id, "conflicting declaration of %q", id.Text)
		return
	}
	scope := p.decls
	if n := len(p.scopes); n > 0 {
		scope = p.scopes[n-1]
		if _, ok := p.params[id.Text]; ok && (n == 1 || p.prototype && n == p.paramDepth) {
			p.fail(id, "conflict with parameter %q", id.Text)
			return
		}
	}
	if prev, exists := scope[id.Text]; exists {
		if d.alias && prev.alias && prev.compatible(d) && prev.readOnly == d.readOnly {
			if d.ctype.variablyModified() || prev.ctype.variablyModified() {
				p.fail(id, "redefinition of variably modified typedef %q", id.Text)
			}
			return
		}
		p.fail(id, "conflicting declaration of %q", id.Text)
		return
	}
	d.pos, d.name = id, id.Text
	scope[id.Text] = d
}

// The implicit array is a type and a name during checking. Storage is
// materialized only when lowering a reference that needs its bytes.
func (p *frontend) functionName(t token) declaration {
	return declaration{name: "@func." + p.signature.name, pos: t, typ: Byte, source: plainChar, readOnly: true, table: true, length: len(p.signature.pos.Text) + 1}
}

// A forward declaration can be completed between the declaration of a
// pointer and its use. Resolve against the current tag scope on demand.
func (p *frontend) completed(d declaration) declaration {
	if incompleteFields(d.fields) {
		d.fields = p.tags[d.tag]
	}
	if incompleteFields(d.record.fields) {
		d.record.fields = p.tags[d.record.tag]
	}
	d.ctype = p.completeTags(d.ctype)
	return d
}
