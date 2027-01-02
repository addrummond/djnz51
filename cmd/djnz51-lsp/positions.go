package main

import (
	"strings"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/parse"
)

// #line can give two physical tokens the same presumed coordinate. Reject
// collisions rather than navigating to the last one encountered.
type coordinate struct {
	source, file string
	line, col    int
}

func (u *unit) mapPositions() {
	tr := u.trace
	u.positions = make(map[coordinate]int, len(tr.Expanded))
	for _, e := range tr.Expanded {
		line := tr.Lines[tr.Tokens[e.Origin].Row]
		key := coordinate{line.Path, line.File, e.Line, e.Col}
		id := e.Origin
		if old, ok := u.positions[key]; ok && old != id {
			id = -1
		}
		u.positions[key] = id
	}
}
func (u *unit) spelling(tok parse.Token) (cpp.Spelling, bool) {
	i, ok := u.positions[coordinate{tok.Source, tok.File, tok.Line, tok.Col}]
	if !ok || i < 0 {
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

func (u *unit) uri(path string) string {
	if name, ok := strings.CutPrefix(path, "<djnz51/"); ok && strings.HasSuffix(name, ">") {
		if lines := u.trace.Sources.Files[path]; lines != nil {
			uri, _ := materialize(strings.TrimSuffix(name, ">"), []byte(strings.Join(lines, "\n")))
			return uri
		}
		return ""
	}
	return fileURI(path)
}
