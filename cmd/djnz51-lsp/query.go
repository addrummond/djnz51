package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/addrummond/djnz51/internal/parse"
)

func (*compiler) capabilities() object {
	return object{
		"hoverProvider": true, "definitionProvider": true, "documentSymbolProvider": true,
		"completionProvider":    object{"triggerCharacters": []string{".", ">", "_", "<", "\"", ":", "/"}},
		"signatureHelpProvider": object{"triggerCharacters": []string{"(", ","}, "retriggerCharacters": []string{","}},
	}
}

type cursor struct {
	*unit
	path     string
	row, col int    // preprocessing row and one-based byte column
	before   string // current physical line, up to the cursor
	next     int    // first spelling starting at or after the cursor
	quoted   bool
	depth    int
}

// Prefer an including unit from the header's own project. A header outside
// the workspace can still inherit a caller's context. Source order breaks ties.
func (v *view) containing(path string) *unit {
	var best *unit
	root := v.owners[path]
	for _, u := range v.units {
		if u.key.source != path && (u.trace == nil || u.trace.Sources.Files[path] == nil) {
			continue
		}
		if u.key.root == root && u.key.source == path {
			return u
		}
		if best == nil || best.key.root != root && u.key.root == root {
			best = u
		}
	}
	return best
}

func (u *unit) cursor(path string, pos position) (cursor, bool) {
	lines := u.trace.Sources.Files[path]
	if pos.Line < 0 || pos.Line >= len(lines) {
		return cursor{}, false
	}
	line := lines[pos.Line]
	col, e := offset(line, position{Character: pos.Character})
	if e != nil {
		return cursor{}, false
	}
	row := -1
	for i, loc := range u.trace.Lines {
		if loc.Path == path && loc.Physical == pos.Line+1 {
			row = i
			if loc.Active {
				break
			}
		}
	}
	if row < 0 {
		return cursor{}, false
	}
	tokens := u.trace.Tokens
	next := sort.Search(len(tokens), func(i int) bool {
		return tokens[i].Row > row || tokens[i].Row == row && tokens[i].Col >= col+1
	})
	comment, quoted := u.trace.Context(row, col+1)
	return cursor{unit: u, path: path, row: row, col: col + 1, before: line[:col], next: next, quoted: quoted}, !comment
}
func (q cursor) token(i int) string {
	if i < 0 || i >= len(q.trace.Tokens) {
		return ""
	}
	t := q.trace.Tokens[i]
	if q.trace.Lines[t.Row].Path != q.path {
		return ""
	}
	return t.Text
}

func (q cursor) macro(name string) *symbol {
	for i := len(q.trace.Directives) - 1; i >= 0; i-- {
		d := q.trace.Directives[i]
		if d.Row > q.row || d.Name != name || d.Include != "" {
			continue
		}
		if d.Undef {
			if d.Row == q.row {
				continue
			}
			return nil
		}
		switch d.Name {
		case "__LINE__":
			d.Body = strconv.Itoa(q.trace.Lines[q.row].Presumed)
		case "__FILE__":
			d.Body = strconv.Quote(q.trace.Lines[q.row].File)
		}
		return macroSymbol(d)
	}
	return nil
}
func (q cursor) word() (string, int) {
	t := q.trace.Tokens
	if q.next < len(t) && t[q.next].Row == q.row && t[q.next].Col == q.col && isName(t[q.next].Text) {
		return t[q.next].Text, q.next
	}
	if q.next > 0 {
		s := t[q.next-1]
		if (s.EndRow > q.row || s.EndRow == q.row && s.End >= q.col) && isName(s.Text) {
			return s.Text, q.next - 1
		}
	}
	// Directive operands do not enter the ordinary expansion stream.
	text := q.trace.Sources.Files[q.path][q.trace.Lines[q.row].Physical-1]
	if !strings.HasPrefix(strings.TrimSpace(text), "#") {
		return "", -1
	}
	start, end := q.col-1, q.col-1
	for start > 0 && nameByte(text[start-1]) {
		start--
	}
	for end < len(text) && nameByte(text[end]) {
		end++
	}
	return text[start:end], -1
}

func (q cursor) lookup(name string, i int) *symbol {
	if name == "" {
		return nil
	}
	if s := q.macro(name); s != nil {
		if s.kind != functionKind || i < 0 || q.token(i+1) == "(" {
			return s
		}
	}
	if i < 0 {
		// The replacement list has no token ordinal. Resolve direct calls
		// against declarations visible just before the macro definition.
		if q.quoted || q.next == 0 {
			return nil
		}
		for _, d := range q.trace.Directives {
			if d.Row != q.row || d.Include != "" || d.Undef || q.col < d.End || slices.Contains(d.Params, name) {
				continue
			}
			line := q.trace.Sources.Files[q.path][q.trace.Lines[q.row].Physical-1]
			end := q.col - 1
			for end < len(line) && nameByte(line[end]) {
				end++
			}
			if !strings.HasPrefix(strings.TrimSpace(line[end:]), "(") {
				return nil
			}
			start := end - len(name)
			prefix := strings.TrimSpace(line[:start])
			if strings.HasSuffix(prefix, ".") || strings.HasSuffix(prefix, "->") || strings.HasSuffix(prefix, "#") {
				return nil
			}
			if s := q.resolve(q.path, name, q.next-1); s != nil && s.kind == functionKind {
				return s
			}
		}
		return nil
	}
	return q.reference(i)
}
func (q cursor) reference(i int) *symbol {
	name := q.token(i)
	if s, checked := q.syms.uses[i]; checked && (s == nil || s.name == name) {
		return s
	}
	switch q.token(i - 1) {
	case ".", "->":
		return q.member(q.base(i-2), name)
	case "struct", "union", "enum":
		var tag *symbol
		for _, s := range q.syms.byName[name] {
			if (s.kind == structKind || s.kind == enumKind) && q.visible(s, q.path, i) {
				tag = s
			}
		}
		return tag
	}
	return q.resolve(q.path, name, i)
}

// For incomplete expressions, use the last complete checked binding. Skip
// balanced subscripts and call arguments, never names from inside an index.
func (q cursor) base(i int) *symbol {
	if q.depth >= 128 {
		return nil
	}
	q.depth++
	for i >= 0 && (q.token(i) == "]" || q.token(i) == ")") {
		right := i
		close, open := q.token(i), "["
		if close == ")" {
			open = "("
		}
		depth := 1
		i--
		for ; i >= 0 && depth > 0; i-- {
			if q.token(i) == close {
				depth++
			} else if q.token(i) == open {
				depth--
			}
		}
		if depth != 0 {
			return nil
		}
		if close == ")" && !(parse.Token{Text: q.token(i)}).Identifier() {
			// Handle a parenthesized designator such as (*ptr).field.
			return q.base(right - 1)
		}
	}
	if i < 0 {
		return nil
	}
	return q.reference(i)
}

func (q cursor) include() string {
	for _, d := range q.trace.Directives {
		if d.Row <= q.row && q.row <= d.EndRow && d.Include != "" {
			return d.Include
		}
	}
	return ""
}
func (q cursor) definition(v *view, s *symbol, docs snapshot) any {
	if header := q.include(); header != "" {
		if uri := q.uri(header, docs); uri != "" {
			return object{"uri": uri, "range": span{}}
		}
	}
	if s == nil || s.at.Row < 0 {
		return nil
	}
	owner := q.unit
	if !s.defined && !s.local && !s.macro && (s.kind == functionKind || s.kind == variableKind) {
		var candidate *symbol
		var found *unit
		for _, other := range v.units {
			if other.key.root != q.key.root || other.syms.byID == nil {
				continue
			}
			if other != q.unit && (s.binding.Static || s.binding.Private) {
				continue
			}
			for _, d := range other.syms.byName[s.name] {
				if d.kind != s.kind || !d.defined || d.local || d.binding.Static != s.binding.Static || d.binding.Private != s.binding.Private {
					continue
				}
				if d.binding.Private && d.id.Source != s.id.Source {
					continue
				}
				if other == q.unit {
					candidate, found = d, other
					break
				}
				if candidate != nil && d.id != candidate.id {
					return q.location(s, docs)
				}
				candidate, found = d, other
			}
			if found == q.unit {
				break
			}
		}
		if candidate != nil {
			s, owner = candidate, found
		}
	}
	return owner.location(s, docs)
}
func (u *unit) location(s *symbol, docs snapshot) any {
	path, r := u.rangeOf(s.at)
	uri := u.uri(path, docs)
	if uri == "" {
		return nil
	}
	return object{"uri": uri, "range": r}
}

func (u *unit) documentSymbols(path string) []object {
	list := []object{}
	add := func(s *symbol) {
		if s.at.Row < 0 || u.trace.Lines[s.at.Row].Path != path {
			return
		}
		_, r := u.rangeOf(s.at)
		extent := r
		if s.extent != nil {
			extent = *s.extent
		}
		list = append(list, object{"name": s.name, "kind": s.kind, "range": extent, "selectionRange": r, "detail": s.label})
	}
	for _, s := range u.syms.all {
		add(s)
	}
	for _, d := range u.trace.Directives {
		if d.Row >= 0 && d.Include == "" && !d.Undef && u.trace.Lines[d.Row].Path == path {
			add(macroSymbol(d))
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i]["range"].(span).Start, list[j]["range"].(span).Start
		return a.Line < b.Line || a.Line == b.Line && a.Character < b.Character
	})
	return list
}

func (q cursor) signature() any {
	depth, param := 0, 0
	for i := q.next - 1; i >= 0; i-- {
		switch q.token(i) {
		case "", ";":
			return nil
		case ")", "]", "}":
			depth++
		case "(", "[", "{":
			if depth > 0 {
				depth--
				continue
			}
			if q.token(i) != "(" {
				return nil
			}
			s := q.lookup(q.token(i-1), i-1)
			if s == nil || s.kind != functionKind {
				return nil
			}
			params := []object{}
			for _, label := range s.params {
				params = append(params, object{"label": label})
			}
			param = min(param, max(0, len(params)-1))
			return object{"activeSignature": 0, "activeParameter": param, "signatures": []object{{"label": s.label, "parameters": params}}}
		case ",":
			if depth == 0 {
				param++
			}
		}
	}
	return nil
}

func (c *compiler) query(ctx context.Context, docs snapshot, method string, params json.RawMessage) (any, error) {
	var p struct {
		TextDocument struct{ URI string }
		Position     position
	}
	if json.Unmarshal(params, &p) != nil {
		return nil, errors.New("invalid document request")
	}
	path, e := documentPath(p.TextDocument.URI)
	if e != nil {
		return nil, e
	}
	if d, open := docs[path]; !open || d.URI != p.TextDocument.URI || isConfigPath(path) {
		return nil, nil
	}
	v, e := c.analyze(ctx, docs)
	if e != nil {
		return nil, e
	}
	if name := cachedHeader(path); name != "" {
		path = "<djnz51/" + name + ">"
	}
	u := v.containing(path)
	if u == nil || u.trace == nil {
		return nil, nil
	}
	if method == "textDocument/documentSymbol" {
		return u.documentSymbols(path), nil
	}
	q, ok := u.cursor(path, p.Position)
	if ok && !q.trace.Lines[q.row].Active && method == "textDocument/definition" && filepath.IsAbs(path) {
		return q.branchDefinition(ctx, docs, v.projects[u.key.root], p.Position)
	}
	if !ok || !q.trace.Lines[q.row].Active {
		return nil, nil
	}
	switch method {
	case "textDocument/signatureHelp":
		return q.signature(), nil
	case "textDocument/completion":
		return q.complete(docs), nil
	}
	name, i := q.word()
	s := q.lookup(name, i)
	if method == "textDocument/definition" {
		return q.definition(v, s, docs), nil
	}
	var detail string
	if i >= 3 && q.token(i-3) == "djnz51" && q.token(i-2) == ":" && q.token(i-1) == ":" {
		detail = attributes[name]
	} else if s != nil {
		detail = u.describe(s)
	}
	if detail == "" {
		return nil, nil
	}
	hover := object{"contents": object{"kind": "plaintext", "value": detail}}
	if i >= 0 {
		_, hover["range"] = u.rangeOf(u.trace.Tokens[i])
	}
	return hover, nil
}

// Recheck only the caller for navigation in an inactive branch. Keep its
// diagnostics and symbol table separate from the active project's cache.
func (q cursor) branchDefinition(ctx context.Context, docs snapshot, p *project, pos position) (any, error) {
	text, ok := q.trace.SelectBranch(q.row)
	if !ok {
		return nil, nil
	}
	overlay := maps.Clone(docs)
	doc := overlay[q.path]
	doc.Text = text
	overlay[q.path] = doc
	units, err := checkUnits(ctx, overlay, []unitKey{q.key}, nil, func(ctx context.Context, k unitKey, read func(string) ([]byte, error)) *unit {
		return p.checkUnit(ctx, k, read, nil)
	})
	if err != nil {
		return nil, err
	}
	u := units[q.key].value
	if u.trace == nil {
		return nil, nil
	}
	selected, ok := u.cursor(q.path, pos)
	if !ok || !selected.trace.Lines[selected.row].Active {
		return nil, nil
	}
	s := selected.lookup(selected.word())
	return selected.definition(&view{units: []*unit{u}}, s, docs), nil
}
