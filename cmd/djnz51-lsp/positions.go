package main

import (
	"cmp"
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/parse"
)

// Group the ordered expansions by line. Avoid storing two long path keys
// per token, especially for device headers. If #line makes multiple physical
// lines indistinguishable, leave the presumed line unmapped.
type sourceLine struct {
	source, file string
	line         int
}

func (u *unit) mapPositions() {
	tr := u.trace
	u.positions = make(map[sourceLine][]cpp.Expansion)
	for i := 0; i < len(tr.Expanded); {
		first := tr.Expanded[i]
		loc := tr.Lines[tr.Tokens[first.Origin].Row]
		key := sourceLine{loc.Path, loc.File, first.Line}
		end := i + 1
		for end < len(tr.Expanded) {
			e := tr.Expanded[end]
			if e.Line != key.line || e.Col <= tr.Expanded[end-1].Col {
				break
			}
			next := tr.Lines[tr.Tokens[e.Origin].Row]
			if next.Path != key.source || next.File != key.file {
				break
			}
			end++
		}
		if _, duplicate := u.positions[key]; duplicate {
			u.positions[key] = nil
		} else {
			u.positions[key] = tr.Expanded[i:end]
		}
		i = end
	}
}

func (u *unit) ordinal(tok parse.Token) int {
	line := u.positions[sourceLine{tok.Source, tok.File, tok.Line}]
	i, ok := slices.BinarySearchFunc(line, tok.Col, func(e cpp.Expansion, col int) int {
		return cmp.Compare(e.Col, col)
	})
	if !ok {
		return -1
	}
	return line[i].Origin
}

func (u *unit) spelling(tok parse.Token) (cpp.Spelling, bool) {
	i := u.ordinal(tok)
	if i < 0 {
		return cpp.Spelling{}, false
	}
	return u.trace.Tokens[i], true
}

func bytePosition(lines []string, n, col int) position {
	if n <= 0 || n > len(lines) {
		return position{}
	}
	s := lines[n-1]
	p, _ := location(s, min(len(s), max(0, col-1)))
	return position{n - 1, p.Character}
}
func (u *unit) rangeOf(s cpp.Spelling) (string, span) {
	first, last := u.trace.Lines[s.Row], u.trace.Lines[s.EndRow]
	lines := u.trace.Sources.Files[first.Path]
	return first.Path, span{bytePosition(lines, first.Physical, s.Col), bytePosition(lines, last.Physical, s.End)}
}

func (u *unit) uri(path string, docs snapshot) string {
	if d, ok := docs[path]; ok {
		return d.URI
	}
	if name, ok := strings.CutPrefix(path, "<djnz51/"); ok && strings.HasSuffix(name, ">") {
		if lines := u.trace.Sources.Files[path]; lines != nil {
			uri, _ := materialize(strings.TrimSuffix(name, ">"), []byte(strings.Join(lines, "\n")))
			return uri
		}
		return ""
	}
	return fileURI(path)
}
