package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/addrummond/djnz51/internal/cpp"
)

func nameByte(b byte) bool {
	return b == '_' || b >= 128 || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}
func isName(s string) bool { return s != "" && nameByte(s[0]) && (s[0] < '0' || s[0] > '9') }

var embeddedHeaders = sync.OnceValue(cpp.Headers)
var attributes = map[string]string{
	"assert_handler":  "Define the assertion failure handler",
	"code_at":         "Place a const object at a fixed CODE address",
	"data":            "Place an object in directly addressed internal RAM",
	"extended_inline": "Declare an extended inline function definition",
	"getchar":         "Define the character input provider",
	"hot":             "Prioritize a function, loop or block for speed",
	"idata":           "Place an object in indirectly addressed internal RAM",
	"interrupt":       "Define an interrupt handler for a vector and optional priority",
	"max_depth":       "Set the maximum recursion depth from 1 to 256",
	"private":         "Restrict a function to its physical source file",
	"putchar":         "Define the character output provider",
	"sbit":            "Declare a bit at an SFR address and bit index",
	"sfr":             "Declare a special function register (SFR) at a byte address",
	"xdata":           "Place an object in XDATA",
	"xdata_at":        "Place an object at a fixed XDATA address",
}

var keywords = strings.Fields("auto break case char const continue default do double else enum extern float for goto if inline int long register restrict return short signed sizeof static struct switch typedef union unsigned void volatile while _Alignas _Alignof _Atomic _Bool _Generic _Noreturn _Static_assert _Thread_local alignas alignof bool constexpr false nullptr static_assert thread_local true typeof typeof_unqual __float24 __int24")

type completions map[string]object

func (items completions) list() []object {
	list := make([]object, 0, len(items))
	for _, item := range items {
		list = append(list, item)
	}
	slices.SortFunc(list, func(a, b object) int { return strings.Compare(a["label"].(string), b["label"].(string)) })
	return list
}
func (items completions) add(name string, kind int, detail string) {
	items[name] = object{"label": name, "kind": kind, "detail": detail}
}
func (items completions) symbol(s *symbol) {
	kind := 6
	switch s.kind {
	case functionKind:
		kind = 3
	case fieldKind:
		kind = 5
	case structKind:
		kind = 22
	case typeKind:
		kind = 25
	case enumKind:
		kind = 13
	case enumeratorKind:
		kind = 20
	case constantKind:
		kind = 21
	}
	items.add(s.name, kind, s.label)
}

// Apply the availability guards of the bundled headers. An earlier -I
// directory or an open project header may supply its own version.
func (q cursor) headerAvailable(name string) bool {
	switch {
	case strings.HasPrefix(name, "efm8"):
		guard := "__" + strings.ToUpper(strings.TrimSuffix(name, ".h")) + "__"
		return q.macro(guard) != nil
	case name == "device.h":
		return q.profile.CIP51()
	case strings.HasPrefix(name, "board/"):
		return q.profile.EFM8SB1()
	case name == "threads.h" || name == "djnz51/threads.h":
		return q.macro("__DJNZ51_THREADS") != nil
	}
	return true
}

func (q cursor) includeItems(docs snapshot, rest string) []object {
	items := completions{}
	if rest == "" || rest[0] != '"' && rest[0] != '<' || strings.ContainsAny(rest[1:], "\"<>") {
		return items.list()
	}
	dir, prefix := filepath.Split(filepath.FromSlash(rest[1:]))
	// File names can contain spaces, punctuation and non-BMP characters.
	// Editor word boundaries do not reliably delimit the typed component.
	lines := q.trace.Sources.Files[q.path]
	n := q.trace.Lines[q.row].Physical
	replace := span{bytePosition(lines, n, q.col-len(prefix)), bytePosition(lines, n, q.col)}
	add := func(name string, folder bool) {
		if !strings.HasPrefix(name, prefix) {
			return
		}
		if folder {
			name += "/"
			items.add(name, 19, "include directory")
		} else {
			items.add(name, 17, "header")
		}
		items[name]["textEdit"] = object{"range": replace, "newText": name}
	}
	for _, header := range embeddedHeaders() {
		if tail, ok := strings.CutPrefix(header, filepath.ToSlash(dir)); ok && q.headerAvailable(header) {
			name, _, folder := strings.Cut(tail, "/")
			add(name, folder)
		}
	}
	dirs := q.includes
	if rest[0] == '"' {
		dirs = append([]string{filepath.Dir(q.path)}, dirs...)
	}
	for _, base := range dirs {
		folder := filepath.Join(base, dir)
		for path := range docs {
			if rel, err := filepath.Rel(folder, path); err == nil && filepath.IsLocal(rel) {
				name, _, subdir := strings.Cut(filepath.ToSlash(rel), "/")
				add(name, subdir)
			}
		}
		entries, _ := os.ReadDir(folder)
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), ".") {
				add(entry.Name(), entry.IsDir())
			}
		}
	}
	return items.list()
}

func (q cursor) complete(docs snapshot) []object {
	items := completions{}
	line := strings.TrimLeft(q.before, " \t")
	directive := strings.HasPrefix(line, "#")
	if directive {
		text := strings.TrimLeft(strings.TrimPrefix(line, "#"), " \t")
		if rest, ok := strings.CutPrefix(text, "include"); ok {
			return q.includeItems(docs, strings.TrimLeft(rest, " \t"))
		}
	}
	if q.quoted {
		return items.list()
	}
	start := len(q.before)
	for start > 0 && nameByte(q.before[start-1]) {
		start--
	}
	prefix := q.before[start:]
	matches := func(name string) bool { return strings.HasPrefix(name, prefix) }
	left := strings.TrimSpace(q.before[:start])
	if strings.HasSuffix(left, "djnz51::") {
		// An unfinished attribute can make the parser discard the enclosing
		// function. Use the active delimiter tokens to filter file-only names.
		depth := 0
		for _, tok := range q.trace.Tokens[:q.next] {
			switch tok.Text {
			case "{":
				depth++
			case "}":
				depth--
			}
		}
		for name, detail := range attributes {
			if depth > 0 && name != "hot" && name != "data" && name != "idata" && name != "xdata" && name != "xdata_at" {
				continue
			}
			if matches(name) {
				items.add(name, 14, detail)
			}
		}
		return items.list()
	}
	if strings.HasSuffix(left, "[[") && matches("djnz51") {
		items.add("djnz51", 9, "compiler attributes")
		return items.list()
	}
	i := q.next - 1
	if prefix != "" {
		i--
	}
	if op := q.token(i); op == "." || op == "->" {
		if base := q.base(i - 1); base != nil {
			for name, id := range q.syms.members[base.binding.Record] {
				if member := q.syms.byID[id]; matches(name) && member != nil {
					items.symbol(member)
				}
			}
		}
		return items.list()
	}
	tag := q.token(i) == "struct" || q.token(i) == "union" || q.token(i) == "enum"
	if !directive {
		if !tag {
			for _, name := range keywords {
				if matches(name) {
					items.add(name, 14, "C keyword")
				}
			}
		}
		for _, s := range q.syms.all {
			if !matches(s.name) || !q.visible(s, q.path, q.next-1) {
				continue
			}
			if tag != (s.kind == structKind || s.kind == enumKind) {
				continue
			}
			if tag && !strings.HasPrefix(s.label, q.token(i)+" ") {
				continue
			}
			items.symbol(s)
		}
	}
	if !tag {
		// The last directive for a name wins. An #undef exposes any
		// underlying C declaration with that spelling.
		seen := map[string]bool{}
		for _, d := range slices.Backward(q.trace.Directives) {
			if d.Row >= q.row || d.Include != "" || !matches(d.Name) || seen[d.Name] {
				continue
			}
			seen[d.Name] = true
			if !d.Undef {
				items.symbol(macroSymbol(d))
			}
		}
	}
	return items.list()
}
