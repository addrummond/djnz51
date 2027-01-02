package cpp

import (
	"context"
	"io"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/addrummond/djnz51/internal/literal"
)

// Trace is optional, translation-unit-local preprocessing information. Locations
// use one-based byte coordinates. Lines is in include order, including skipped
// lines. A line can have several occurrences (e.g. an X-macro include).
type Trace struct {
	Sources    Sources
	Lines      []Line
	Tokens     []Spelling
	Expanded   []Expansion
	Directives []Directive
	Warnings   []Diagnostic

	ctx     context.Context
	read    func(string) ([]byte, error)
	block   int
	columns map[int][]int
}

// Line records both names. Presumed names must never be used for disk access.
type Line struct {
	Path, File              string
	Physical, Presumed      int
	Active                  bool
	blockComment, continued bool
}

// Spelling identifies an original preprocessing token before macro expansion.
// Row and EndRow index Trace.Lines. End is exclusive, also for spliced tokens.
type Spelling struct {
	Text                  string
	Row, Col, EndRow, End int
}

// Expansion connects a parser coordinate to a spelling. A replacement token
// points at the invocation. An argument token retains its own spelling.
type Expansion struct {
	Text      string
	Line, Col int
	Origin    int // index into Tokens
}

// Directive records active changes only. Row -1 denotes a predefined macro.
// Include is the resolved name, including the <djnz51/...> virtual namespace.
type Directive struct {
	Row, Col, EndRow, End     int
	Name, Body, Include       string
	Params                    []string
	Function, Variadic, Undef bool
}

// ProcessTracked runs normal preprocessing against an editor snapshot. read
// receives absolute candidate paths, including unsuccessful lookups. On an
// edit, use only the previous unit's lengths to size new, independent buffers.
func ProcessTracked(ctx context.Context, path string, includes, defines []string, read func(string) ([]byte, error), prior *Trace) ([]byte, *Trace, error) {
	t := &Trace{ctx: ctx, read: read}
	if prior != nil {
		t.Lines = make([]Line, 0, len(prior.Lines)+16)
		t.Tokens = make([]Spelling, 0, len(prior.Tokens)+64)
		t.Expanded = make([]Expansion, 0, len(prior.Tokens)*5/4+64)
		t.Directives = make([]Directive, 0, len(prior.Directives)+16)
	}
	t.Sources.trace = t
	data, err := processUnit(path, includes, defines, nil, &t.Sources, nil, time.Now(), io.Discard, nil)
	t.Sources.trace = nil
	t.ctx, t.read, t.columns = nil, nil, nil
	return data, t, err
}

// Headers lists the compiler-supplied include spellings for completion.
func Headers() []string {
	var out []string
	fs.WalkDir(targetHeaders, "include", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, strings.TrimPrefix(name, "include/"))
		}
		return err
	})
	return out
}

func (t *Trace) lines(path, file string, start, presumed, end int, active, blockComment bool) {
	for n := start; n <= end; n++ {
		t.Lines = append(t.Lines, Line{path, file, n, presumed + n - start, active, blockComment, n > start})
	}
}

// Context classifies the cursor using the comment state from preprocessing.
// Replay just the prefix of its logical line. The final sentinel is blanked
// by stripComments if typing at this point would extend a comment.
func (t *Trace) Context(row, col int) (comment, quoted bool) {
	loc := t.Lines[row]
	lines := t.Sources.Files[loc.Path]
	first := row
	for t.Lines[first].continued {
		first--
	}
	prefix := lines[loc.Physical-1][:col-1]
	if first != row {
		var joined strings.Builder
		for i := first; i < row; i++ {
			line := lines[t.Lines[i].Physical-1]
			joined.WriteString(strings.TrimSuffix(line, "\\"))
		}
		prefix = joined.String() + prefix
	}
	block := loc.blockComment
	if !block && !strings.ContainsAny(prefix, "/\"'") {
		return false, false
	}
	stripped := stripComments(prefix+"@", &block)
	if stripped[len(stripped)-1] == ' ' {
		return true, false
	}
	stripped = stripped[:len(stripped)-1]
	for i := 0; i < len(stripped); i = tokenEnd(stripped, i) {
		if _, literal, closed := literalTokenEnd(stripped, i); literal && !closed {
			return false, true
		}
	}
	return false, false
}

// Ask the same universal-character-name normalizer to map physical byte
// boundaries. Only lines containing normalized identifiers need this table.
func (t *Trace) escapedColumns(row int, raw string, continuations int) {
	if t.columns == nil {
		t.columns = map[int][]int{}
	}
	offsets := make([]int, len(raw)+1)
	for i := range offsets {
		offsets[i] = i
	}
	literal.IdentifierNamesAt(raw, offsets)
	start := 0
	for i := 0; i <= continuations; i++ {
		loc := t.Lines[row+i]
		n := len(t.Sources.Files[loc.Path][loc.Physical-1])
		if i < continuations {
			n--
		}
		t.columns[row+i] = offsets[start : start+n+1]
		start += n
	}
}

func (t *Trace) column(row, col int) int {
	if offsets := t.columns[row]; len(offsets) > 0 {
		return sort.Search(len(offsets), func(i int) bool { return offsets[i] >= offsets[0]+col })
	}
	return col
}

func (t *Trace) define(row, col int, name string, m *macro, breaks []int) {
	endRow, end := row, col+len(name)
	firstBase, lastBase := 0, 0
	for _, off := range breaks {
		if off >= end-1 {
			break
		}
		endRow++
		lastBase = off
		if off < col {
			row++
			firstBase = off
		}
	}
	col -= firstBase
	end -= lastBase
	t.Directives = append(t.Directives, Directive{
		Row: row, Col: t.column(row, col), EndRow: endRow, End: t.column(endRow, end),
		Name: name, Body: m.body, Params: m.params, Function: m.fn, Variadic: m.variadic,
	})
}

// Recover offsets while tokens still refer to the unexpanded stream. Splicing
// removes bytes before tokenization, so a single token can span several lines.
func (t *Trace) input(text string, breaks []int, tokens []ppToken) {
	row, base, i := t.block, 0, 0
	for k := range tokens {
		for i < len(text) && space(text[i]) {
			if text[i] == '\n' {
				row++
				base = i + 1
			}
			i++
		}
		for len(breaks) > 0 && breaks[0] <= i {
			row++
			base = max(base, breaks[0])
			breaks = breaks[1:]
		}
		word := tokens[k].text
		start, col := row, i-base+1
		i += len(word)
		for len(breaks) > 0 && breaks[0] < i {
			row++
			base = breaks[0]
			breaks = breaks[1:]
		}
		t.Tokens = append(t.Tokens, Spelling{word, start, t.column(start, col), row, t.column(row, i-base+1)})
		tokens[k].origin = uint32(len(t.Tokens))
	}
}

// Preserve the expanded prefix of a failed block for indexing. The original
// error still terminates preprocessing. Never treat a partial _Pragma as C.
func (t *Trace) partial(tokens []ppToken, line int) string {
	for i, tok := range tokens {
		if tok.text == "_Pragma" {
			tokens = tokens[:i]
			break
		}
	}
	text := spelling(tokens, line)
	t.output(text, line, tokens)
	return text
}

// Read back the actual separators inserted by spelling, without introducing
// a callback in the compiler's tight token-writing loop.
func (t *Trace) output(text string, line int, tokens []ppToken) {
	base, i := 0, 0
	var remaining, operator, startLine int
	for _, tok := range tokens {
		for i < len(text) && space(text[i]) {
			if text[i] == '\n' {
				line++
				base = i + 1
			}
			i++
		}
		// expandLine replaces a valid _Pragma ( literal ) with one space
		// and its original newlines before the parser reads this block.
		if tok.text == "_Pragma" && remaining == 0 {
			remaining, operator, startLine = 4, i, line
		}
		if remaining > 0 {
			i += len(tok.text)
			remaining--
			if remaining == 0 {
				if line == startLine {
					base += i - operator - 1
				} else {
					base = i
				}
			}
			continue
		}
		if tok.origin != 0 {
			t.Expanded = append(t.Expanded, Expansion{tok.text, line, i - base + 1, int(tok.origin) - 1})
		}
		i += len(tok.text)
	}
}

// SelectBranch builds an editor-only copy with the conditionals enclosing
// the requested physical line selected. Preserve line numbers for navigation.
func (t *Trace) SelectBranch(row int) (string, bool) {
	loc := t.Lines[row]
	lines := t.Sources.Files[loc.Path]
	type branch struct{ first, end int }
	var stack []branch
	block := false
	for i := 0; i < loc.Physical-1; i++ {
		raw, end, _ := literal.LogicalLine(lines, i)
		line := strings.TrimSpace(stripComments(raw, &block))
		if strings.HasPrefix(line, "#") {
			word, _ := splitDirective(strings.TrimSpace(line[1:]))
			switch word {
			case "if", "ifdef", "ifndef":
				stack = append(stack, branch{i, end})
			case "else", "elif":
				if len(stack) == 0 {
					return "", false
				}
				stack[len(stack)-1].end = end
			case "endif":
				if len(stack) == 0 {
					return "", false
				}
				stack = stack[:len(stack)-1]
			}
		}
		i = end
	}
	if len(stack) == 0 {
		return "", false
	}
	selected := append([]string(nil), lines...)
	for _, b := range stack {
		selected[b.first] = "#if 1"
		clear(selected[b.first+1 : b.end+1])
	}
	return strings.Join(selected, "\n"), true
}

// HeaderText returns the normalized source as it appears in a preprocessing trace.
func HeaderText(name string) (string, error) {
	data, err := targetHeaders.ReadFile("include/" + name)
	return strings.ReplaceAll(string(data), "\r\n", "\n"), err
}
