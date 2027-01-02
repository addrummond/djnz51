package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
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

func (c *compiler) initialize(p initializeParams) object {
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
	return c.capabilities()
}

type unit struct {
	key       unitKey
	profile   target.Profile
	trace     *cpp.Trace
	positions map[sourceLine][]cpp.Expansion
	syms      symbols
	includes  []string
	issues    reports
}
type view struct {
	projects map[string]*project
	units    []*unit
	owners   map[string]string
	issues   reports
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
		var prior *cpp.Trace
		if old, ok := c.prior[k]; ok {
			prior = old.value.trace
		}
		if name := cachedHeader(k.source); name != "" {
			// Recreate the include context when the caller is closed or the
			// header was reached through an inactive conditional.
			if name == "djnz51/format.h" {
				name = "stdio.h"
			}
			standalone := *p
			standalone.Includes = nil
			return standalone.checkUnit(ctx, k, func(path string) ([]byte, error) {
				if path != k.source {
					return nil, fs.ErrNotExist
				}
				return []byte("#include <" + name + ">\n"), nil
			}, prior)
		}
		return p.checkUnit(ctx, k, read, prior)
	}
	next, err := checkUnits(ctx, docs, plan.keys, c.prior, run)
	if err != nil {
		return nil, err
	}
	// A header shares the macros, target and preceding declarations of its
	// caller. Fall back to a standalone check only when no caller is known.
	var extra []unitKey
	for _, header := range plan.headers {
		source := header.source
		if name := cachedHeader(source); name != "" {
			source = "<djnz51/" + name + ">"
		}
		included := false
		for _, entry := range next {
			if tr := entry.value.trace; tr != nil && tr.Sources.Files[source] != nil {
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
	v := &view{projects: plan.projects, issues: plan.issues, owners: plan.owners}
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

func (p *project) checkUnit(ctx context.Context, k unitKey, read func(string) ([]byte, error), prior *cpp.Trace) *unit {
	u := &unit{key: k, includes: p.Includes, profile: p.profile, issues: reports{}}
	u.check(ctx, p, read, prior)
	return u
}

func (u *unit) check(ctx context.Context, p *project, read func(string) ([]byte, error), prior *cpp.Trace) {
	// Editor buffers routinely end in the middle of a token. Contain unexpected
	// frontend panics to the affected translation unit.
	defer func() {
		if r := recover(); r != nil {
			u.add(u.key.source, span{}, 1, fmt.Sprintf("frontend error: %v", r))
			u.syms = symbols{}
		}
	}()
	data, tr, err := cpp.ProcessTracked(ctx, u.key.source, p.Includes, p.Defines, read, prior)
	u.trace = tr
	// Locations and the syntax tree are only needed while constructing the
	// immutable symbol index. Keep original tokens for cursor queries.
	defer func() {
		u.positions = nil
		tr.Expanded = nil
	}()
	u.mapPositions()
	for _, w := range tr.Warnings {
		u.preprocessIssue(w, 2)
	}
	preprocessFailed := err != nil
	if preprocessFailed {
		var pp cpp.Diagnostic
		if errors.As(err, &pp) {
			u.preprocessIssue(pp, 1)
		} else {
			u.add(u.key.source, span{}, 1, err.Error())
		}
	}
	if ctx.Err() != nil || preprocessFailed && len(data) == 0 {
		return
	}
	idx, err := ir.IndexUnit(ir.Unit{Name: u.key.source, Source: data}, p.model, len(tr.Expanded)+1)
	if err != nil && ctx.Err() == nil {
		idx = u.recoverScope(idx, data, p.model)
	}
	u.collect(idx)
	if err == nil || preprocessFailed {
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
		// The preprocessor terminates even the final physical line with
		// a newline. Map the lexer's EOF sentinel to the end of the buffer
		// independently of the last #line directive.
		if d.At.Text == "" && d.At.Source == u.key.source && d.At.Col == 1 {
			lines := tr.Sources.Files[u.key.source]
			end := bytePosition(lines, len(lines), len(lines[len(lines)-1])+1)
			u.add(u.key.source, span{end, end}, 1, d.Message)
		} else if s, ok := u.spelling(d.At); ok {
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
	if d.TraceRow >= 0 {
		line := u.trace.Lines[d.TraceRow]
		file, n = line.Path, line.Physical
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
func (u *unit) recoverScope(original *ir.Index, data []byte, model ir.MemoryModel) *ir.Index {
	tree := original.Tree
	if len(tree.Declarations) == 0 || tree.Declarations[len(tree.Declarations)-1].Invalid == "" {
		return original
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
				return original
			}
			closers = closers[:len(closers)-1]
		}
	}
	if len(closers) == 0 || len(closers) > 512 {
		return original
	}
	data = fmt.Appendf(data, "\n#line 1 %q\n", recoveryFile)
	for _, ch := range slices.Backward(closers) {
		if ch == '}' {
			data = append(data, ';')
		}
		data = append(data, ch)
	}
	data = append(data, ';', '\n')
	idx, _ := ir.IndexUnit(ir.Unit{Name: u.key.source, Source: data}, model, len(u.trace.Expanded)+len(closers)*2+2)
	if len(idx.Declarations) >= len(original.Declarations) {
		return idx
	}
	return original
}
