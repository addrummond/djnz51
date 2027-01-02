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

	// Only needed while checking. Keep source names off the normal ABI slots.
	parameters map[*formalType]token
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
		parameters:   make(map[*formalType]token),
	}
	var errs diagnostics
	newModule(model, nil).checkUnit(input, 0, false, false, nil, &errs, idx)
	idx.parameters = nil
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

var scalarNames = [...]string{
	Void: "void", Byte: "unsigned char", Sbyte: "signed char",
	Int: "int", Uint: "unsigned int", Int24: "__int24", Uint24: "unsigned __int24",
	Long: "long", Ulong: "unsigned long", Uint48: "unsigned 48-bit",
	LongLong: "long long", UlongLong: "unsigned long long",
	Float24: "__float24", Float: "float", Double: "double", LongDouble: "long double",
}

// Describe the abstract declarator from the outermost layer inward. The
// bounds in a[2][3] keep that order, and (*)[3] differs from *[3].
func describeType(t *sourceType) string {
	// A typedef can reuse a callback type many times. Bound the total
	// expansion of a single label, including all nested parameters.
	budget := 256
	return describeLayers(t, &budget)
}

func describeLayers(t *sourceType, budget *int) string {
	var decl string
	for ; t != nil; t = t.element {
		if *budget == 0 {
			return "…"
		}
		*budget--
		var q string
		if t.qualifiers.constant() {
			q += "const "
		}
		if t.qualifiers.volatile() {
			q += "volatile "
		}
		if t.qualifiers&restrictPointer != 0 {
			q += "restrict "
		}
		if t.atomic != 0 {
			q += "_Atomic "
		}
		switch t.kind {
		case cFunction:
			// A top-level function gets named parameters in the symbol
			// index. A nested function describes a callback type.
			if fn := t.signature; decl != "" && fn != nil {
				var args []string
				for k := range fn.params {
					args = append(args, describeLayers(fn.formalType(k).bodySlot().ctype, budget))
				}
				if fn.variadic {
					args = append(args, "...")
				} else if len(args) == 0 && !fn.unspecified {
					args = append(args, "void")
				}
				decl += "(" + strings.Join(args, ", ") + ")"
			}
		case cPointer:
			decl = strings.TrimSpace("*" + q + decl)
			if t.element != nil && (t.element.kind == cArray || t.element.kind == cFunction) {
				decl = "(" + decl + ")"
			}
		case cArray:
			switch {
			case t.star:
				decl += "[*]"
			case t.bound > 0:
				decl += fmt.Sprintf("[%d]", t.bound)
			default:
				decl += "[]"
			}
		default:
			if decl != "" && decl[0] != '[' {
				decl = " " + decl
			}
			return q + baseName(t) + decl
		}
	}
	return ""
}

func baseName(t *sourceType) string {
	switch {
	case t.kind == cRecord:
		tag := t.record.tag
		kind := "struct"
		if len(t.record.fields) > 0 && t.record.fields[0].union {
			kind = "union"
		}
		if strings.HasPrefix(tag, "@anonymous.") {
			return kind
		}
		return kind + " " + tag[strings.LastIndexByte(tag, '.')+1:]
	case t.source == plainChar:
		return "char"
	case t.source == shortInt:
		if t.scalar == Uint {
			return "unsigned short"
		}
		return "short"
	case t.scalar == boolPointee:
		return "_Bool"
	case int(t.scalar) < len(scalarNames):
		return scalarNames[t.scalar]
	}
	return ""
}
