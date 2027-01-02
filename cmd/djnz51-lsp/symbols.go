package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/parse"
)

// LSP SymbolKind. CompletionItemKind uses a different numbering.
const (
	fieldKind      = 8
	enumKind       = 10
	functionKind   = 12
	variableKind   = 13
	constantKind   = 14
	enumeratorKind = 22
	structKind     = 23
	typeKind       = 26
)

type symbol struct {
	name                  string
	at                    cpp.Spelling
	extent                *span
	id                    parse.Token
	kind                  int
	binding               ir.Binding
	params                []string
	label                 string
	defined, local, macro bool
	start, end            int // spelling indices for lexical visibility
}
type scope struct{ start, end int }
type symbols struct {
	members map[string]map[string]parse.Token
	all     []*symbol
	byID    map[parse.Token]*symbol
	uses    map[int]*symbol
	byName  map[string][]*symbol
}

func (u *unit) scopeEnd(t parse.Token) int {
	if t.File == recoveryFile {
		return len(u.trace.Tokens)
	}
	return u.ordinal(t)
}

func (u *unit) collect(idx *ir.Index) {
	u.syms = symbols{members: idx.Members, byID: map[parse.Token]*symbol{}, byName: map[string][]*symbol{}, uses: map[int]*symbol{}}
	var scopes []scope
	fields := map[*parse.Declaration]bool{}
	parameters := map[*parse.Declaration]bool{}
	// Use the parser's block and for-statement extents. A declaration in a
	// nested block shadows its predecessor only through that block's end.
	parse.Inspect(idx.Tree, func(n parse.Node) bool {
		switch n := n.(type) {
		case *parse.Stmt:
			switch n.Kind {
			case parse.StmtBlock, parse.StmtFor, parse.StmtIf, parse.StmtSwitch, parse.StmtWhile, parse.StmtDo:
				a, b := u.ordinal(n.At), u.scopeEnd(n.End)
				if a >= 0 && b >= a {
					scopes = append(scopes, scope{a, b})
				}
			}
		case *parse.Operator:
			for _, d := range n.Params {
				parameters[d] = true
			}
		case *parse.Specifiers:
			for _, spec := range n.Sequence {
				if spec.Operand != nil {
					for _, d := range spec.Operand.Members {
						fields[d] = true
					}
				}
			}
		}
		return true
	})
	add := func(id parse.Token, kind int, defined bool) *symbol {
		start := u.ordinal(id)
		if start < 0 || id.Text == "" {
			return nil
		}
		if s := u.syms.byID[id]; s != nil {
			return s
		}
		at := u.trace.Tokens[start]
		b := idx.Declarations[id]
		s := &symbol{id: id, at: at, name: id.Text, kind: kind, binding: b, defined: defined, start: start, end: len(u.trace.Tokens)}
		for _, block := range scopes {
			if start >= block.start && start <= block.end && block.end <= s.end {
				s.local = true
				s.end = block.end
			}
		}
		s.label = strings.TrimSpace(b.Type + " " + s.name)
		if b.Alias {
			s.label = "typedef " + s.label
		}
		if b.Constant != "" {
			s.label += " = " + b.Constant
		}
		u.syms.all = append(u.syms.all, s)
		u.syms.byID[id] = s
		u.syms.byName[s.name] = append(u.syms.byName[s.name], s)
		return s
	}
	parse.Inspect(idx.Tree, func(n parse.Node) bool {
		switch node := n.(type) {
		case *parse.Specifiers:
			for _, spec := range node.Sequence {
				op := spec.Operand
				if op != nil && op.Defined && op.Tag.Text != "" {
					kind := structKind
					if spec.At.Text == "enum" {
						kind = enumKind
					}
					if s := add(op.Tag, kind, true); s != nil {
						s.label = spec.At.Text + " " + s.name
					}
				}
			}
		case *parse.Enumerator:
			add(node.Name, enumeratorKind, true)
		case *parse.Declaration:
			if parameters[node] {
				return true
			}
			external := slices.ContainsFunc(node.Storage, func(t parse.Token) bool { return t.Text == "extern" })
			for _, item := range node.Declarators {
				if item.Declarator == nil {
					continue
				}
				kind := variableKind
				defined := !external || item.Init != nil
				switch {
				case fields[node]:
					kind = fieldKind
				case node.Typedef:
					kind = typeKind
				case len(item.Ops) > 0 && item.Ops[0].Kind == parse.FunctionOp:
					kind = functionKind
					defined = node.Body != nil
				case idx.Declarations[item.Name].Constant != "":
					kind = constantKind
				}
				s := add(item.Name, kind, defined)
				if s == nil || kind != functionKind {
					continue
				}
				if node.Body != nil {
					first, last := u.ordinal(node.At), u.ordinal(node.Body.End)
					if first >= 0 && first <= s.start && last >= s.start {
						file, start := u.rangeOf(u.trace.Tokens[first])
						endFile, end := u.rangeOf(u.trace.Tokens[last])
						if file == endFile && file == u.trace.Lines[s.at.Row].Path {
							s.extent = &span{start.Start, end.End}
						}
					}
				}
				op := item.Ops[0]
				for k, typ := range s.binding.Parameters {
					var name parse.Token
					if k < len(op.Identifiers) {
						name = op.Identifiers[k]
					} else if k < len(op.Params) && len(op.Params[k].Declarators) > 0 {
						name = op.Params[k].Declarators[0].Name
					}
					s.params = append(s.params, strings.TrimSpace(typ+" "+name.Text))
					if node.Body != nil && name.Text != "" {
						if param := add(name, variableKind, true); param != nil {
							param.local = true
							param.end = u.scopeEnd(node.Body.End)
							if param.binding.Type == "" {
								param.label = typ + " " + name.Text
							}
						}
					}
				}
				if op.Variadic {
					s.params = append(s.params, "...")
				}
				args := strings.Join(s.params, ", ")
				if args == "" && len(op.Params) == 1 {
					args = "void"
				}
				s.label += "(" + args + ")"
			}
		}
		return true
	})
	// One argument spelling can occur in multiple expansions. Keep an
	// explicit nil when the checker resolved it to different declarations,
	// so a cursor query cannot pick a result based on map iteration order.
	record := func(i int, s *symbol) {
		if old, ok := u.syms.uses[i]; ok && old != s {
			s = nil
		}
		u.syms.uses[i] = s
	}
	for use, id := range idx.Uses {
		i := u.ordinal(use)
		if s := u.syms.byID[id]; i >= 0 && s != nil && u.trace.Tokens[i].Text == use.Text {
			record(i, s)
		}
	}
	for _, s := range u.syms.all {
		if s.at.Text == s.name {
			record(s.start, s)
		}
	}
	slices.SortStableFunc(u.syms.all, func(a, b *symbol) int { return a.start - b.start })
}

func (u *unit) visible(s *symbol, path string, i int) bool {
	return s.kind != fieldKind && s.start <= i && i < s.end && (!s.binding.Private || s.id.Source == path)
}

func (u *unit) resolve(path, name string, i int) *symbol {
	var best *symbol
	for _, s := range u.syms.byName[name] {
		if !u.visible(s, path, i) || s.kind == structKind || s.kind == enumKind {
			continue
		}
		if best == nil || s.local && !best.local || s.local == best.local && s.start > best.start {
			best = s
		}
	}
	return best
}
func (u *unit) member(base *symbol, name string) *symbol {
	if base == nil {
		return nil
	}
	return u.syms.byID[u.syms.members[base.binding.Record][name]]
}

func macroSymbol(d cpp.Directive) *symbol {
	s := &symbol{name: d.Name, macro: true, kind: constantKind, defined: true}
	s.at = cpp.Spelling{Text: d.Name, Row: d.Row, EndRow: d.EndRow, Col: d.Col, End: d.End}
	s.label = "#define " + d.Name
	if d.Function {
		s.params = slices.Clone(d.Params)
		if d.Variadic && len(s.params) > 0 {
			s.params[len(s.params)-1] = "..."
		}
		s.label += "(" + strings.Join(s.params, ", ") + ")"
		s.kind = functionKind
	}
	if d.Body != "" {
		s.label += " " + d.Body
	}
	return s
}

func (u *unit) describe(s *symbol) string {
	var notes []string
	if reg := s.binding.Register; reg != nil && reg.Bit {
		notes = append(notes, "1-bit")
	} else if s.binding.Width > 0 {
		notes = append(notes, fmt.Sprintf("%d-bit", s.binding.Width*8))
	}
	if reg := s.binding.Register; reg != nil {
		kind := "SFR"
		if reg.Bit {
			kind = "bit address"
		}
		notes = append(notes, fmt.Sprintf("%s 0x%02X", kind, reg.Address))
		for _, r := range u.profile.Registers() {
			if !reg.Bit && r.Name == s.name && int(r.Address) == reg.Address {
				notes = append(notes, "page "+r.Page)
				for _, f := range r.Fields {
					notes = append(notes, fmt.Sprintf("%s 0x%02X %s", f.Name, f.Mask, f.Access))
				}
				break
			}
			if !reg.Bit {
				continue
			}
			for _, f := range r.Fields {
				if r.BitName(f) == s.name && int(r.Address)+f.Shift() == reg.Address {
					notes = append(notes, fmt.Sprintf("%s (0x%02X) bit %d, %s, mask 0x%02X", r.Name, r.Address, f.Shift(), f.Access, f.Mask))
					for _, v := range f.Values {
						notes = append(notes, fmt.Sprintf("%s = %d", v.Name, v.Code))
					}
				}
			}
		}
	}
	if s.binding.Private {
		notes = append(notes, "source-private")
	} else if s.binding.Static {
		notes = append(notes, "static")
	}
	if len(notes) == 0 {
		return s.label
	}
	return s.label + "\n" + strings.Join(notes, " · ")
}
