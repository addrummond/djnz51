// Package cpp implements the small, deterministic C preprocessor subset used by djnz51.
package cpp

import (
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/addrummond/djnz51/internal/literal"
)

// Only ship djnz51's own headers. Vendor headers belong in external -I directories.
//
//go:embed include/board
//go:embed include/threads.h include/time.h include/djnz51/threads.h
//go:embed include/device.h include/efm8sb1.h include/efm8bb3.h include/efm8lb1.h include/efm8ub1.h include/efm8ub2.h
//go:embed include/assert.h include/djnz51.h include/iso646.h include/limits.h
//go:embed include/stdalign.h include/stdarg.h include/stdbool.h include/stddef.h
//go:embed include/uchar.h include/stdint.h include/stdnoreturn.h include/stdatomic.h include/string.h include/stdlib.h include/stdio.h include/djnz51/format.h
//go:embed include/stdbit.h include/stdckdint.h
//go:embed include/fenv.h include/float.h include/float24.h include/math.h include/tgmath.h
var targetHeaders embed.FS

type macro struct {
	params   []string
	body     string
	fn       bool
	variadic bool
	tokens   []ppToken
	optional bool
}

type conditional struct {
	parentActive bool
	active       bool
	seenElse     bool
	taken        bool
}

// Sources holds snapshots from the actual preprocessing inputs, including
// in-memory overlays. A #line filename never authorizes reading a file.
type Sources struct {
	Files     map[string][]string
	remap     map[position]position
	constants map[position]map[byte]string
	trace     *Trace
}

type position struct {
	path string
	line int
}

// Physical resolves a presumed #line location to the buffer compiled.
// Do not guess if multiple input lines claim the same location.
func (s *Sources) Physical(file string, line int) (string, int) {
	if p, ok := s.remap[position{file, line}]; ok {
		return p.path, p.line
	}
	return file, line
}

type processor struct {
	input, result []ppToken

	shared       *inputCache
	warnings     io.Writer
	skipped      map[string][]int
	sources      *Sources
	overlay      map[string][]byte
	macros       map[string]*macro
	once         map[string]bool
	includeDepth int
	line         int
	trace        *Trace
}

const maxExpansionDepth = 100

// Process preprocesses one translation unit. Command-line defines are NAME or
// NAME=value. Includes and definitions are local to this call.
func Process(path string, includes, defines []string) ([]byte, error) {
	return ProcessOverlay(path, includes, defines, nil)
}

// ProcessSource preprocesses an embedded translation unit with an isolated
// set of macros. Quoted includes resolve relative to the supplied name.
func ProcessSource(name string, source []byte, defines []string, sources *Sources) ([]byte, error) {
	path, err := filepath.Abs(name)
	if err != nil {
		return nil, err
	}
	return ProcessWithSources(path, nil, defines, map[string][]byte{path: source}, sources)
}

// ProcessOverlay substitutes buffers keyed by absolute file paths. Quoted
// includes, line numbers and diagnostics retain their original coordinates.
func ProcessOverlay(path string, includes, defines []string, overlay map[string][]byte) ([]byte, error) {
	return ProcessWithSources(path, includes, defines, overlay, nil)
}

// ProcessWithSources also captures the files used for an optional listing.
func ProcessWithSources(path string, includes, defines []string, overlay map[string][]byte, sources *Sources) ([]byte, error) {
	return ProcessWithSkipped(path, includes, defines, overlay, sources, nil)
}

// ProcessWithSkipped records nonempty source lines excluded by conditional
// compilation. Comments, blank lines and directives cannot hide a statement.
func ProcessWithSkipped(path string, includes, defines []string, overlay map[string][]byte, sources *Sources, skipped map[string][]int) ([]byte, error) {
	return processUnit(path, includes, defines, overlay, sources, skipped, time.Now(), os.Stderr, nil)
}

func processUnit(path string, includes, defines []string, overlay map[string][]byte, sources *Sources, skipped map[string][]int, stamp time.Time, warnings io.Writer, shared *inputCache) ([]byte, error) {
	if epoch, ok := os.LookupEnv("SOURCE_DATE_EPOCH"); ok {
		seconds, err := strconv.ParseInt(epoch, 10, 64)
		if err != nil || seconds < 0 || seconds > 253402300799 {
			return nil, fmt.Errorf("invalid SOURCE_DATE_EPOCH %q", epoch)
		}
		stamp = time.Unix(seconds, 0).UTC()
	}
	p := &processor{shared: shared, warnings: warnings, skipped: skipped, sources: sources, macros: map[string]*macro{
		"__has_include":            {body: "__has_include"},
		"__has_embed":              {body: "__has_embed"},
		"__STDC_EMBED_NOT_FOUND__": {body: "0"},
		"__STDC_EMBED_FOUND__":     {body: "1"},
		"__STDC_EMBED_EMPTY__":     {body: "2"},
		"__DATE__":                 {body: strconv.Quote(stamp.Format("Jan _2 2006"))},
		"__TIME__":                 {body: strconv.Quote(stamp.Format("15:04:05"))},
		"__STDC__":                 {body: "1"},
		"__STDC_VERSION__":         {body: "201112L"},
		"__DJNZ51__":               {body: "1"},
		"__STDC_HOSTED__":          {body: "0"},
		"__STDC_UTF_16__":          {body: "1"},
		"__STDC_UTF_32__":          {body: "1"},
		"__STDC_NO_COMPLEX__":      {body: "1"},
		"__STDC_NO_THREADS__":      {body: "1"},
	}, overlay: overlay}
	if sources != nil {
		p.trace = sources.trace
	}
	for _, define := range defines {
		name, value, hasValue := strings.Cut(define, "=")
		if !identifier(name) || protected(name) {
			return nil, fmt.Errorf("command line: invalid macro definition %q", define)
		}
		if !hasValue {
			value = "1"
		}
		if name == "__DJNZ51_THREADS" {
			delete(p.macros, "__STDC_NO_THREADS__")
		}
		p.macros[name] = &macro{body: value}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	data, ok := overlay[abs]
	if p.trace != nil {
		for name, m := range p.macros {
			p.trace.define(-1, 0, name, m, nil)
		}
		for _, name := range []string{"__LINE__", "__FILE__"} {
			p.trace.define(-1, 0, name, &macro{}, nil)
		}
		data, err = p.trace.read(abs)
		if err != nil {
			return nil, err
		}
	} else if !ok {
		data, err = os.ReadFile(abs)
		if err != nil {
			return nil, err
		}
	}
	var out strings.Builder
	if err := p.processFile(abs, data, includes, &out); err != nil {
		if p.trace != nil {
			// An editor can still index completed declarations before a failed directive.
			return []byte(out.String()), err
		}
		return nil, err
	}
	// Before the first line marker, the parser uses the input spelling.
	if skipped != nil && path != abs && len(skipped[abs]) > 0 {
		skipped[path] = skipped[abs]
	}
	return []byte(out.String()), nil
}

func (p *processor) processFile(clean string, data []byte, includes []string, out *strings.Builder) error {
	if p.once[clean] {
		return nil
	}
	if p.includeDepth >= maxExpansionDepth {
		return fmt.Errorf("%s: include nesting exceeded %d files", clean, maxExpansionDepth)
	}
	p.includeDepth++
	defer func() { p.includeDepth-- }()

	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if p.sources != nil {
		if p.sources.Files == nil {
			p.sources.Files = map[string][]string{}
		}
		p.sources.Files[clean] = lines
	}
	conditions := []conditional{}
	active := true
	inBlockComment := false
	// #line changes the presumed location but never the directory used
	// to resolve a quoted include. Splicing still counts physical lines.
	file, delta := clean, 0
	// Rescanning uses the token's logical line. Only definedness matters here.
	p.macros["__LINE__"] = &macro{}
	fileMacro := &macro{body: strconv.Quote(file)}
	p.macros["__FILE__"] = fileMacro
	for index := 0; index < len(lines); index++ {
		physical := index + 1
		lineNo := physical + delta
		raw, end, breaks := literal.LogicalLine(lines, index)
		index = end
		row := 0
		if p.trace != nil {
			if err := p.trace.ctx.Err(); err != nil {
				return err
			}
			row = len(p.trace.Lines)
			p.trace.lines(clean, file, physical, lineNo, end+1, active)
		}
		blanks := strings.Repeat("\n", end+2-physical)
		p.line = lineNo
		cleaned := stripComments(raw, &inBlockComment)
		directiveLine := literal.IdentifierNamesAt(cleaned, breaks)
		if p.trace != nil && len(directiveLine) != len(cleaned) {
			p.trace.escapedColumns(row, cleaned, len(breaks))
		}
		trimmed := strings.TrimSpace(directiveLine)
		if strings.HasPrefix(trimmed, "#") {
			directive := strings.TrimSpace(strings.TrimPrefix(trimmed, "#"))
			word, rest := splitDirective(directive)
			rest = strings.TrimSpace(rest)
			switch word {
			case "pragma":
				if active {
					if err := p.pragma(clean, rest); err != nil {
						return p.fail(file, lineNo, err.Error())
					}
				}
				out.WriteString(blanks)
			case "":
				if active && rest != "" {
					return p.fail(file, lineNo, "invalid directive")
				}
				out.WriteString(blanks)
			case "ifdef", "ifndef", "if":
				parent := active
				condition := false
				if parent {
					switch word {
					case "ifdef":
						if !identifier(rest) {
							return p.fail(file, lineNo, "expected one macro name after #ifdef")
						}
						_, condition = p.macros[rest]
					case "ifndef":
						if !identifier(rest) {
							return p.fail(file, lineNo, "expected one macro name after #ifndef")
						}
						_, defined := p.macros[rest]
						condition = !defined
					case "if":
						var err error
						condition, err = p.conditionAt(rest, resources{clean, includes}, file)
						if err != nil {
							return p.fail(file, lineNo, err.Error())
						}
					}
				}
				active = parent && condition
				conditions = append(conditions, conditional{parentActive: parent, active: active, taken: active})
				out.WriteString(blanks)
			case "elif":
				if len(conditions) == 0 || conditions[len(conditions)-1].seenElse {
					return p.fail(file, lineNo, "unmatched #elif")
				}
				current := &conditions[len(conditions)-1]
				active = false
				if current.parentActive && !current.taken {
					var err error
					active, err = p.conditionAt(rest, resources{clean, includes}, file)
					if err != nil {
						return p.fail(file, lineNo, err.Error())
					}
				}
				current.active = active
				current.taken = current.taken || active
				out.WriteString(blanks)
			case "else":
				if rest != "" || len(conditions) == 0 {
					return p.fail(file, lineNo, "unmatched or malformed #else")
				}
				current := &conditions[len(conditions)-1]
				if current.seenElse {
					return p.fail(file, lineNo, "duplicate #else")
				}
				current.seenElse = true
				active = current.parentActive && !current.taken
				current.active = active
				out.WriteString(blanks)
			case "endif":
				if rest != "" || len(conditions) == 0 {
					return p.fail(file, lineNo, "unmatched or malformed #endif")
				}
				conditions = conditions[:len(conditions)-1]
				active = true
				if len(conditions) > 0 {
					active = conditions[len(conditions)-1].active
				}
				out.WriteString(blanks)
			case "define":
				if active {
					if err := p.define(rest); err != nil {
						return p.fail(file, lineNo, err.Error())
					}
					if p.trace != nil {
						name, _ := splitDirective(rest)
						p.trace.define(row, strings.LastIndex(directiveLine, rest)+1, name, p.macros[name], breaks)
					}
				}
				out.WriteString(blanks)
			case "undef":
				if active {
					if !identifier(rest) {
						return p.fail(file, lineNo, "expected one macro name after #undef")
					}
					if protected(rest) {
						return p.fail(file, lineNo, "cannot undefine "+rest)
					}
					delete(p.macros, rest)
					if p.trace != nil {
						p.trace.Directives = append(p.trace.Directives, Directive{Row: row, Name: rest, Undef: true})
					}
				}
				out.WriteString(blanks)
			case "warning":
				if active {
					p.warning(file, lineNo, rest)
				}
				out.WriteString(blanks)
			case "line":
				if !active {
					out.WriteString(blanks)
					continue
				}
				expanded, err := p.expand(rest)
				if err != nil {
					return p.fail(file, lineNo, err.Error())
				}
				digits, suffix := splitLineNumber(strings.TrimSpace(expanded))
				n, err := strconv.ParseUint(digits, 10, 31)
				if err != nil || n == 0 {
					return p.fail(file, lineNo, "invalid #line number")
				}
				if suffix != "" {
					name, err := strconv.Unquote(suffix)
					if err != nil || suffix[0] != '"' {
						return p.fail(file, lineNo, "invalid #line file name")
					}
					file = name
					fileMacro = &macro{body: strconv.Quote(file)}
					p.macros["__FILE__"] = fileMacro
				}
				delta = int(n) - (index + 2)
				fmt.Fprintf(out, "#line %d %q\n", n, file)
			case "embed":
				if active {
					bytes, err := p.embed(resources{clean, includes}, rest, false)
					if err != nil {
						return p.fail(file, lineNo, err.Error())
					}
					out.WriteString(bytes)
				}
				out.WriteString(blanks)
			case "include":
				if !active {
					out.WriteString(blanks)
					continue
				}
				included, contents, err := p.header(resources{clean, includes}, rest, false)
				if err != nil {
					return p.fail(file, lineNo, err.Error())
				}
				if p.trace != nil {
					p.trace.Directives = append(p.trace.Directives, Directive{Row: row, EndRow: row + len(breaks), Include: included, Name: rest, Col: strings.LastIndex(directiveLine, rest) + 1})
				}
				fmt.Fprintf(out, "#line 1 %q 1\n", included)
				if err := p.processFile(included, contents, includes, out); err != nil {
					return err
				}
				p.macros["__FILE__"] = fileMacro
				fmt.Fprintf(out, "#line %d %q 2\n", index+2+delta, file)
			default:
				if active {
					if word == "error" {
						return p.fail(file, lineNo, "#"+word+" "+rest)
					}
					return p.fail(file, lineNo, "unsupported directive #"+word)
				}
				out.WriteString(blanks)
			}
			continue
		}
		if active {
			// Ordinary newlines are whitespace, even between a macro name
			// and its argument list. Directives delimit expansion streams.
			var block strings.Builder
			block.WriteString(directiveLine)
			block.WriteByte('\n')
			for index+1 < len(lines) {
				raw, end, offsets := literal.LogicalLine(lines, index+1)
				comment := inBlockComment
				cleaned := stripComments(raw, &comment)
				next := literal.IdentifierNamesAt(cleaned, offsets)
				if strings.HasPrefix(strings.TrimSpace(next), "#") {
					break
				}
				if p.trace != nil {
					start := len(p.trace.Lines)
					p.trace.lines(clean, file, index+2, index+2+delta, end+1, true)
					if len(next) != len(cleaned) {
						p.trace.escapedColumns(start, cleaned, len(offsets))
					}
				}
				for _, off := range offsets {
					breaks = append(breaks, block.Len()+off)
				}
				block.WriteString(next)
				block.WriteByte('\n')
				index, inBlockComment = end, comment
			}
			if p.trace != nil {
				p.trace.block = row
			}
			expanded, err := p.expandLine(clean, file, block.String(), breaks)
			if err != nil {
				return p.fail(file, p.line, err.Error())
			}
			if p.sources != nil && (delta != 0 || file != clean) {
				if p.sources.remap == nil {
					p.sources.remap = map[position]position{}
				}
				for i, line := range strings.Split(expanded, "\n") {
					if strings.TrimSpace(line) == "" {
						continue
					}
					key, pos := position{file, lineNo + i}, position{clean, physical + i}
					if old, ok := p.sources.remap[key]; ok && old != pos {
						pos = position{}
					}
					p.sources.remap[key] = pos
				}
			}
			out.WriteString(expanded)
			continue
		}
		if p.skipped != nil && trimmed != "" && !strings.HasPrefix(file, "<djnz51/") {
			p.skipped[file] = append(p.skipped[file], lineNo)
		}
		out.WriteString(blanks)
	}
	if inBlockComment {
		return p.fail(file, len(lines)+delta, "unterminated block comment")
	}
	if len(conditions) != 0 {
		return p.fail(file, len(lines)+delta, "unterminated conditional directive")
	}
	return nil
}

func splitLineNumber(s string) (string, string) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i], strings.TrimSpace(s[i:])
}

func (p *processor) define(text string) error {
	if text == "" || !identifierStart(text[0]) {
		return fmt.Errorf("expected macro name after #define")
	}
	i := 1
	for i < len(text) && identifierByte(text[i]) {
		i++
	}
	name := text[:i]
	if protected(name) {
		return fmt.Errorf("cannot define %s", name)
	}
	if i < len(text) && text[i] != '(' && !space(text[i]) {
		return fmt.Errorf("expected whitespace after macro name %s", name)
	}
	cache := p.shared
	if p.includeDepth <= 1 {
		cache = nil
	}
	if cache != nil {
		if v, ok := cache.defs.Load(text); ok {
			return p.install(name, v.(*macro))
		}
		if cache.used.Load() >= inputBudget || len(text) > inputBudget {
			cache = nil
		} else {
			// The tokens can outlive this translation unit. Do not keep
			// an entire input file alive through a substring.
			text = strings.Clone(text)
		}
	}
	m := &macro{}
	if i < len(text) && text[i] == '(' {
		m.fn = true
		i++
		end := strings.IndexByte(text[i:], ')')
		if end < 0 {
			return fmt.Errorf("unterminated parameter list for macro %s", name)
		}
		params := strings.TrimSpace(text[i : i+end])
		i += end + 1
		if params != "" {
			list := strings.Split(params, ",")
			for index, param := range list {
				param = strings.TrimSpace(param)
				if param == "..." && index == len(list)-1 {
					m.variadic = true
					param = "__VA_ARGS__"
				} else if !identifier(param) || param == "__VA_ARGS__" || param == "__VA_OPT__" {
					return fmt.Errorf("invalid parameter %q for macro %s", param, name)
				}
				for _, previous := range m.params {
					if previous == param {
						return fmt.Errorf("duplicate parameter %q for macro %s", param, name)
					}
				}
				m.params = append(m.params, param)
			}
		}
	}
	m.body = strings.TrimSpace(text[i:])
	var err error
	m.tokens, err = tokenize(m.body, 0)
	if err != nil {
		return err
	}
	if err = m.validate(m.tokens, false); err != nil {
		return err
	}
	if cache != nil {
		// Estimate the definition, table entry and slice storage on 64-bit hosts.
		cost := int64(192 + len(text) + cap(m.tokens)*72 + cap(m.params)*16)
		if cache.used.Add(cost) <= inputBudget {
			cache.defs.Store(text, m)
		}
	}
	return p.install(name, m)
}

func (p *processor) install(name string, m *macro) error {
	if old, ok := p.macros[name]; ok {
		tokens := old.tokens
		if tokens == nil {
			tokens, _ = tokenize(old.body, 0)
		}
		if old.fn != m.fn || old.variadic != m.variadic || !slices.Equal(old.params, m.params) || !slices.EqualFunc(tokens, m.tokens, func(a, b ppToken) bool { return a.text == b.text && (a.gap == "") == (b.gap == "") }) {
			return fmt.Errorf("incompatible redefinition of %s", name)
		}
	}
	p.macros[name] = m
	return nil
}

func protected(name string) bool {
	switch name {
	case "__STDC_UTF_16__", "__STDC_UTF_32__", "__STDC_NO_COMPLEX__", "__STDC_NO_THREADS__", "__STDC_NO_VLA__", "__STDC_EMBED_FOUND__", "__STDC_EMBED_NOT_FOUND__", "__STDC_EMBED_EMPTY__":
		return true
	case "defined", "__FILE__", "__LINE__", "__DATE__", "__TIME__", "__STDC__", "__STDC_VERSION__", "__STDC_HOSTED__", "__has_include", "__has_embed", "__VA_ARGS__", "__VA_OPT__":
		return true
	}
	return false
}

func parseHeader(text string) (name string, angled bool, err error) {
	if strings.HasPrefix(text, `"`) {
		end := strings.IndexByte(text[1:], '"')
		if end < 0 || strings.TrimSpace(text[end+2:]) != "" {
			return "", false, fmt.Errorf("malformed quoted include")
		}
		return text[1 : end+1], false, nil
	}
	if strings.HasPrefix(text, "<") {
		end := strings.IndexByte(text[1:], '>')
		if end < 0 || strings.TrimSpace(text[end+2:]) != "" {
			return "", false, fmt.Errorf("malformed angle include")
		}
		return text[1 : end+1], true, nil
	}
	return "", false, fmt.Errorf("include must use a quoted or angle header name")
}

// Cache individual search candidates, including misses. The include
// order still depends on the requesting file and whether the name was
// quoted. A probe only checks existence and never reads the header.
func (p *processor) headerPath(path string) (string, error) {
	cache := p.shared
	if p.overlay != nil {
		cache = nil
	}
	if cache != nil {
		if hit, ok := cache.paths.Load(path); ok {
			return hit.(string), nil
		}
	}
	candidate, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if _, ok := p.overlay[candidate]; ok {
		return candidate, nil
	}
	info, err := os.Stat(candidate)
	if errors.Is(err, os.ErrNotExist) || err == nil && info.IsDir() {
		candidate = ""
	} else if err != nil {
		return "", err
	}
	if cache != nil && cache.used.Add(int64(len(path)+len(candidate)+96)) <= inputBudget {
		cache.paths.Store(strings.Clone(path), candidate)
	}
	return candidate, nil
}

// Files on disk have absolute paths. A virtual target header has no
// directory on disk from which to resolve a quoted include.
func (p *processor) header(r resources, raw string, probe bool) (string, []byte, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "<") && !strings.HasPrefix(raw, `"`) {
		expanded, err := p.expand(raw)
		if err != nil {
			return "", nil, err
		}
		raw = strings.TrimSpace(expanded)
	}
	name, angled, err := parseHeader(raw)
	if err != nil || name == "" {
		return "", nil, fmt.Errorf("invalid include %q", raw)
	}
	current, dirs := r.file, r.includes
	if !angled && filepath.IsAbs(current) {
		dirs = append([]string{filepath.Dir(current)}, dirs...)
	}
	for _, dir := range dirs {
		if p.trace != nil {
			candidate, err := filepath.Abs(filepath.Join(dir, name))
			if err != nil {
				return "", nil, err
			}
			data, err := p.trace.read(candidate)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return candidate, data, err
		}
		candidate, err := p.headerPath(filepath.Join(dir, name))
		if err != nil {
			return "", nil, err
		}
		if candidate == "" {
			continue
		}
		if data, ok := p.overlay[candidate]; ok {
			return candidate, data, nil
		}
		if probe {
			return candidate, nil, nil
		}
		data, err := os.ReadFile(candidate)
		return candidate, data, err
	}
	// embed.FS validates the original path components. Cleaning a name
	// here would let a misspelled path silently select a target header.
	if data, err := targetHeaders.ReadFile("include/" + name); err == nil {
		return "<djnz51/" + name + ">", data, nil
	}
	if probe {
		return "", nil, nil
	}
	return "", nil, fmt.Errorf("include %q not found", name)
}

func identifier(name string) bool {
	if name == "" || !identifierStart(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !identifierByte(name[i]) {
			return false
		}
	}
	return true
}

func identifierStart(b byte) bool {
	return b >= 128 || b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}
func identifierByte(b byte) bool { return identifierStart(b) || b >= '0' && b <= '9' }

// Diagnostic preserves the location and message separately for tooling.
type Diagnostic struct {
	File    string
	Line    int
	Message string
	// TraceRow records the occurrence before a later #line can reuse it.
	TraceRow int
}

func (d Diagnostic) Error() string {
	return fmt.Sprintf("%s:%d: %s", d.File, d.Line, d.Message)
}

func (p *processor) diagnostic(file string, line int, message string) Diagnostic {
	d := Diagnostic{file, line, message, -1}
	if p.trace != nil {
		for i, at := range slices.Backward(p.trace.Lines) {
			if at.File == file && at.Presumed == line {
				d.TraceRow = i
				break
			}
		}
	}
	return d
}

func (p *processor) warning(file string, line int, message string) {
	if p.trace != nil {
		p.trace.Warnings = append(p.trace.Warnings, p.diagnostic(file, line, message))
		return
	}
	fmt.Fprintf(p.warnings, "%s:%d: warning: %s\n", file, line, message)
}
func (p *processor) fail(path string, line int, message string) error {
	return p.diagnostic(path, line, message)
}

func splitDirective(s string) (string, string) {
	for i := 0; i < len(s); i++ {
		if !identifierByte(s[i]) {
			return s[:i], s[i:]
		}
	}
	return s, ""
}

// stripComments blanks C comments while retaining strings and source positions.
func stripComments(line string, inBlock *bool) string {
	if !*inBlock && !strings.Contains(line, "/") {
		return line
	}
	var out strings.Builder
	out.Grow(len(line))
	for i := 0; i < len(line); {
		if *inBlock {
			if i+1 < len(line) && line[i:i+2] == "*/" {
				*inBlock = false
				out.WriteString("  ")
				i += 2
			} else {
				out.WriteByte(' ')
				i++
			}
			continue
		}
		if i+1 < len(line) && line[i:i+2] == "/*" {
			*inBlock = true
			out.WriteString("  ")
			i += 2
			continue
		}
		if i+1 < len(line) && line[i:i+2] == "//" {
			out.WriteString(strings.Repeat(" ", len(line)-i))
			break
		}
		end := tokenEnd(line, i)
		out.WriteString(line[i:end])
		i = end
	}
	return out.String()
}
