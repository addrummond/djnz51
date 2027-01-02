package ir

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/addrummond/djnz51/internal/parse"
)

// Index retains only source-level facts for an editor. Its keys are parser
// tokens, including their physical source and presumed line and column.
type Index struct {
	Tree         *parse.Unit
	Declarations map[parse.Token]Binding
	Uses         map[parse.Token]parse.Token
	Members      map[string]map[string]parse.Token
}

// Binding describes the C type before lowering or address specialization.
// Record is an opaque, scope-specific key into Members. Width is in bytes.
type Binding struct {
	Type, Record, Constant             string
	Width                              int
	Static, Private, Alias, Enumerator bool
	Register                           *Register
	Parameters                         []string
	Variadic                           bool
}

// IndexUnit runs the checker on one recovered tree. It returns partial facts
// on errors and stops before lowering, linking and instruction selection.
func IndexUnit(u Unit, model MemoryModel, tokenHint int) (*Index, error) {
	input := readUnit(u, false, tokenHint)
	idx := &Index{
		Tree:         input.tree,
		Declarations: make(map[token]Binding),
		Uses:         make(map[token]token),
		Members:      make(map[string]map[string]token),
	}
	var errs diagnostics
	newModule(model, nil).checkUnit(input, 0, false, false, nil, &errs, idx)
	return idx, errors.Join(errs...)
}

// Collect final aliases, tentative definitions and registers before leaving
// the translation unit. External linkage is a separate, whole-program phase.
func (p *frontend) finishIndex() {
	for _, d := range p.decls {
		p.indexDeclaration(d)
	}
	for name, r := range p.module.Registers {
		if d, ok := p.decls[name]; ok {
			b := p.index.Declarations[d.pos]
			b.Register = &r
			p.index.Declarations[d.pos] = b
		}
	}
}

func (p *frontend) indexDeclaration(d declaration) {
	if d.pos.Text == "" {
		return
	}
	b := p.indexType(d.sourceType())
	b.Static, b.Private, b.Alias, b.Enumerator = d.static, d.private, d.alias, d.enumerator
	if d.function {
		b.Variadic = d.variadic
		for j := range d.params {
			b.Parameters = append(b.Parameters, describeType(d.formalType(j).bodySlot().ctype))
		}
	}
	if (d.enumerator || d.constexpr && d.constant != nil && d.tag == "" && d.length == 0) && !d.typ.real() {
		if d.typ.Signed() {
			b.Constant = strconv.FormatInt(signedValue(d.value, d.typ), 10)
		} else {
			b.Constant = strconv.FormatUint(d.value, 10)
		}
	}
	p.index.Declarations[d.pos] = b
}
func (p *frontend) indexType(t *sourceType) Binding {
	b := Binding{Type: describeType(t)}
	if t == nil {
		return b
	}
	if t.kind != cFunction {
		b.Width = t.size(p.pointerType())
	} else {
		t = t.element
	}
	for t != nil && (t.kind == cPointer || t.kind == cArray) {
		t = t.element
	}
	if t != nil && t.kind == cRecord {
		b.Record = t.record.tag
	}
	return b
}
func describeType(t *sourceType) string {
	if t == nil {
		return ""
	}
	var q string
	if t.qualifiers.constant() {
		q += "const "
	}
	if t.qualifiers.volatile() {
		q += "volatile "
	}
	if t.atomic != 0 {
		q += "_Atomic "
	}
	switch t.kind {
	case cFunction:
		return describeType(t.element)
	case cPointer:
		return strings.TrimSpace(describeType(t.element) + " *" + q)
	case cArray:
		suffix := "[]"
		if t.bound > 0 {
			suffix = fmt.Sprintf("[%d]", t.bound)
		}
		return describeType(t.element) + suffix
	case cRecord:
		tag := t.record.tag
		kind := "struct"
		if len(t.record.fields) > 0 && t.record.fields[0].union {
			kind = "union"
		}
		if strings.HasPrefix(tag, "@anonymous.") {
			return q + kind
		}
		return q + kind + " " + tag[strings.LastIndexByte(tag, '.')+1:]
	}
	if t.source == plainChar {
		return q + "char"
	}
	if t.source == shortInt {
		if t.scalar == Uint {
			return q + "unsigned short"
		}
		return q + "short"
	}
	if t.scalar == boolPointee {
		return q + "_Bool"
	}
	names := [...]string{"void", "unsigned char", "signed char", "int", "unsigned int", "__int24", "unsigned __int24", "long", "unsigned long", "unsigned 48-bit", "long long", "unsigned long long", "__float24", "float", "double", "long double"}
	if int(t.scalar) >= len(names) {
		return ""
	}
	return q + names[t.scalar]
}
