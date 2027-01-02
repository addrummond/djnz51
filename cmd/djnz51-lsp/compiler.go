package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

type compiler struct{}

func (compiler) capabilities() object { return object{} }
func (compiler) query(context.Context, snapshot, string, json.RawMessage) (any, error) {
	return nil, nil
}

func (compiler) check(ctx context.Context, docs snapshot) reports {
	result := reports{}
	overlay := map[string][]byte{}
	for path, d := range docs {
		overlay[path] = []byte(d.Text)
	}
	profile, _ := target.Parse("efm8bb3")
	for path, d := range docs {
		if ctx.Err() != nil {
			return nil
		}
		if filepath.Ext(path) != ".c" {
			continue
		}
		result[d.URI] = nil
		sources := new(cpp.Sources)
		data, err := cpp.ProcessWithSources(path, nil, profile.Defines(), overlay, sources)
		if err == nil {
			err = ir.CheckUnitWithPointers(ir.Unit{Name: path, Source: data}, profile.FarPointers())
		}
		if err == nil {
			continue
		}
		issues := []error{err}
		if group, ok := err.(interface{ Unwrap() []error }); ok {
			issues = group.Unwrap()
		}
		for _, issue := range issues {
			file, line, message := path, 1, issue.Error()
			var syntax ir.Diagnostic
			var pp cpp.Diagnostic
			if errors.As(issue, &syntax) {
				file, line = sources.Physical(syntax.At.File, syntax.At.Line)
				message = syntax.Message
			} else if errors.As(issue, &pp) {
				file, line = sources.Physical(pp.File, pp.Line)
				message = pp.Message
			}
			if !filepath.IsAbs(file) || line <= 0 {
				file, line = path, 1
			}
			uri := fileURI(file)
			if open, ok := docs[file]; ok {
				uri = open.URI
			}
			start, end := position{line - 1, 0}, position{line - 1, 0}
			if lines := sources.Files[file]; len(lines) >= line {
				text := lines[line-1]
				col, _ := location(text, len(text)-len(strings.TrimLeft(text, " \t")))
				limit, _ := location(text, len(text))
				start.Character, end.Character = col.Character, limit.Character
			}
			result[uri] = append(result[uri], diagnostic{span{start, end}, 1, "djnz51", message})
		}
	}
	return result
}
