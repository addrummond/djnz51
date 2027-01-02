package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

// Each server owns its cache. The compiler and clients never share mutable
// syntax, declarations or the lifetime of an editor document.
type compiler struct {
	roots []string
	mu    sync.Mutex
	prior unitCache[*unit]
}

func (c *compiler) initialize(raw json.RawMessage) {
	var p struct {
		RootURI          string
		WorkspaceFolders []struct{ URI string }
	}
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	for _, folder := range p.WorkspaceFolders {
		if root, e := pathOf(folder.URI); e == nil {
			c.roots = append(c.roots, root)
		}
	}
	if len(c.roots) == 0 {
		if root, e := pathOf(p.RootURI); e == nil {
			c.roots = []string{root}
		}
	}
}

type unit struct {
	key       unitKey
	profile   target.Profile
	trace     *cpp.Trace
	index     *ir.Index
	positions map[coordinate]int
	syms      symbols
	includes  []string
	issues    reports
}
type view struct {
	units  []*unit
	issues reports
}

func (c *compiler) check(ctx context.Context, docs snapshot) reports {
	v, err := c.analyze(ctx, docs)
	if err != nil {
		return nil
	}
	return v.issues
}

func (c *compiler) analyze(ctx context.Context, docs snapshot) (*view, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	plan := planProjects(c.roots, docs)
	run := func(ctx context.Context, k unitKey, read func(string) ([]byte, error)) *unit {
		p := plan.projects[k.root]
		u := &unit{key: k, includes: p.Includes, profile: p.profile, issues: reports{}}
		u.check(ctx, p, read)
		return u
	}
	next, err := checkUnits(ctx, docs, plan.keys, c.prior, run)
	if err != nil {
		return nil, err
	}
	// A header shares the macros, target and preceding declarations of its
	// caller. Fall back to a standalone check only when no caller is known.
	var extra []unitKey
	for _, header := range plan.headers {
		included := false
		for _, entry := range next {
			if tr := entry.value.trace; tr != nil && tr.Sources.Files[header.source] != nil {
				included = true
				break
			}
		}
		if !included {
			extra = append(extra, header)
		}
	}
	if len(extra) > 0 {
		more, e := checkUnits(ctx, docs, extra, c.prior, run)
		if e != nil {
			return nil, e
		}
		for key, val := range more {
			next[key] = val
		}
	}
	c.prior = next
	v := &view{issues: plan.issues}
	for _, key := range append(plan.keys, extra...) {
		u := next[key].value
		v.units = append(v.units, u)
		for uri, issues := range u.issues {
			for _, issue := range issues {
				if !slices.Contains(v.issues[uri], issue) {
					v.issues[uri] = append(v.issues[uri], issue)
				}
			}
		}
	}
	// Use the client's URI spelling (drive letters, percent escaping).
	for path, d := range docs {
		uri := fileURI(path)
		ds := v.issues[uri]
		delete(v.issues, uri)
		v.issues[d.URI] = ds
	}
	return v, nil
}

func (u *unit) check(ctx context.Context, p *project, read func(string) ([]byte, error)) {
	// Editor buffers routinely end in the middle of a token. Contain unexpected
	// frontend panics to the affected translation unit.
	defer func() {
		if r := recover(); r != nil {
			u.add(u.key.source, span{}, 1, fmt.Sprintf("frontend error: %v", r))
			u.index = nil
		}
	}()
	data, tr, err := cpp.ProcessTracked(ctx, u.key.source, p.Includes, p.Defines, read)
	u.trace = tr
	u.mapPositions()
	for _, w := range tr.Warnings {
		u.preprocessIssue(w, 2)
	}
	if err != nil {
		var pp cpp.Diagnostic
		if errors.As(err, &pp) {
			u.preprocessIssue(pp, 1)
		} else {
			u.add(u.key.source, span{}, 1, err.Error())
		}
		return
	}
	if ctx.Err() != nil {
		return
	}
	u.index, err = ir.IndexUnit(ir.Unit{Name: u.key.source, Source: data}, p.model)
	if err != nil && ctx.Err() == nil {
		u.recoverScope(data, p.model)
	}
	u.collect()
	if err == nil {
		return
	}
	issues := []error{err}
	if group, ok := err.(interface{ Unwrap() []error }); ok {
		issues = group.Unwrap()
	}
	for _, issue := range issues {
		var d ir.Diagnostic
		if !errors.As(issue, &d) {
			u.add(u.key.source, span{}, 1, issue.Error())
			continue
		}
		if s, ok := u.spelling(d.At); ok {
			file, r := u.rangeOf(s)
			u.add(file, r, 1, d.Message)
		} else {
			file, line := tr.Sources.Physical(d.At.File, d.At.Line)
			u.lineIssue(file, line, 1, d.Message)
		}
	}
}
func (u *unit) preprocessIssue(d cpp.Diagnostic, severity int) {
	file, n := u.key.source, 1
	for _, line := range u.trace.Lines {
		if line.File == d.File && line.Presumed == d.Line {
			file, n = line.Path, line.Physical
		}
	}
	u.lineIssue(file, n, severity, d.Message)
}
func (u *unit) lineIssue(path string, n, severity int, message string) {
	if lines := u.trace.Sources.Files[path]; n > 0 && n <= len(lines) {
		text := lines[n-1]
		start := len(text) - len(strings.TrimLeft(text, " \t"))
		u.add(path, span{bytePosition(lines, n, start+1), bytePosition(lines, n, len(text)+1)}, severity, message)
	} else {
		u.add(u.key.source, span{}, severity, message)
	}
}
func (u *unit) add(path string, r span, severity int, message string) {
	if !filepath.IsAbs(path) {
		message = path + ": " + message
		path, r = u.key.source, span{}
	}
	uri := fileURI(path)
	u.issues[uri] = append(u.issues[uri], diagnostic{r, severity, "djnz51", message})
}

const recoveryFile = "<djnz51-lsp-end>"

// A missing closing brace makes the strict parser discard the entire function,
// including the declarations preceding the cursor. Ask the same checker for a
// second, index-only pass with unmatched delimiters closed. Never report errors
// or locations from that pass.
func (u *unit) recoverScope(data []byte, model ir.MemoryModel) {
	tree := u.index.Tree
	if len(tree.Declarations) == 0 || tree.Declarations[len(tree.Declarations)-1].Invalid == "" {
		return
	}
	var closers []byte
	for _, tok := range u.trace.Expanded {
		switch tok.Text {
		case "(":
			closers = append(closers, ')')
		case "[":
			closers = append(closers, ']')
		case "{":
			closers = append(closers, '}')
		case ")", "]", "}":
			if len(closers) == 0 || closers[len(closers)-1] != tok.Text[0] {
				return
			}
			closers = closers[:len(closers)-1]
		}
	}
	if len(closers) == 0 || len(closers) > 512 {
		return
	}
	data = fmt.Appendf(data, "\n#line 1 %q\n", recoveryFile)
	for _, ch := range slices.Backward(closers) {
		if ch == '}' {
			data = append(data, ';')
		}
		data = append(data, ch)
	}
	data = append(data, ';', '\n')
	idx, _ := ir.IndexUnit(ir.Unit{Name: u.key.source, Source: data}, model)
	if len(idx.Declarations) >= len(u.index.Declarations) {
		u.index = idx
	}
}
