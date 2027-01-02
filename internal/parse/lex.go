package parse

import (
	"strconv"
	"strings"

	"github.com/addrummond/djnz51/internal/literal"
)

type Token struct {
	Text, File string
	Line, Col  int
	Source     string // Physical source file, independent of #line.
}

func digit(b byte) bool  { return b >= '0' && b <= '9' }
func letter(b byte) bool { return b >= 128 || b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

// The driver normally supplies preprocessed text. For direct C input,
// keep the physical position of each token across continued lines.
func spliceLines(s string) (string, []int) {
	if !strings.Contains(s, "\\\n") && !strings.Contains(s, "\\\r") {
		return s, nil
	}
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n")
	var text strings.Builder
	var breaks []int
	for i := 0; i < len(lines); i++ {
		line, end, offsets := literal.LogicalLine(lines, i)
		if i > 0 {
			text.WriteByte('\n')
		}
		for _, off := range offsets {
			breaks = append(breaks, text.Len()+off)
		}
		text.WriteString(line)
		i = end
	}
	return text.String(), breaks
}

func Lex(s, file string, report func(Token, string)) []Token {
	return lex(s, file, report, nil, 0)
}

// Preserve literal spelling for definition comparisons, even when the
// expression parser needs a normalized token.
func lex(s, file string, report func(Token, string), raw map[int]string, hint int) []Token {
	s, breaks := spliceLines(s)
	s = literal.IdentifierNamesAt(s, breaks)
	size := len(s)
	var out []Token
	if hint > 0 {
		out = make([]Token, 0, hint)
	}
	line, col := 1, 1
	source := file
	var parents []string
	step := func() {
		if s[0] == '\n' {
			line++
			col = 1
		} else {
			col++
		}
		s = s[1:]
	}
	for {
		for len(breaks) > 0 && breaks[0] <= size-len(s) {
			line++
			col = 1 + size - len(s) - breaks[0]
			breaks = breaks[1:]
		}
		if len(s) == 0 {
			break
		}
		start := Token{Line: line, Col: col, File: file, Source: source}
		switch {
		case strings.ContainsRune(" \n\r\t\v\f", rune(s[0])):
			step()
			continue
		case strings.HasPrefix(s, "//"):
			for len(s) > 0 && s[0] != '\n' {
				step()
			}
			continue
		case strings.HasPrefix(s, "/*"):
			step()
			step()
			for len(s) > 0 && !strings.HasPrefix(s, "*/") {
				step()
			}
			if len(s) == 0 {
				report(start, "unterminated comment")
				continue
			}
			step()
			step()
			continue
		case col == 1 && strings.HasPrefix(s, "#line "):
			// cpp emits markers on entry to and return from an included file.
			marker, rest, _ := strings.Cut(s[6:], "\n")
			number, path, _ := strings.Cut(marker, " ")
			n, err := strconv.Atoi(number)
			// Include markers carry entry and return flags. A user
			// #line directive changes only the presumed location.
			path, enter := strings.CutSuffix(path, " 1")
			path, leave := strings.CutSuffix(path, " 2")
			name, pathErr := strconv.Unquote(path)
			if err != nil || n <= 0 || pathErr != nil || leave && (enter || len(parents) == 0) {
				report(start, "invalid source marker")
				s = rest
				line++
				continue
			}
			if enter {
				parents = append(parents, source)
				source = name
			} else if leave {
				source = parents[len(parents)-1]
				parents = parents[:len(parents)-1]
			}
			line, file, s = n, name, rest
			continue
		case literal.Quote(s) >= 0:
			q := literal.Quote(s)
			n := q + 1
			for n < len(s) && s[n] != s[q] && s[n] != '\n' {
				if s[n] == '\\' {
					n++
				}
				n++
			}
			if n >= len(s) || s[n] != s[q] {
				report(start, "unterminated quoted literal")
				s = s[min(n, len(s)):]
				col += n
				continue
			}
			start.Text = s[:n+1]
			out = append(out, start)
			col += n + 1
			s = s[n+1:]
			continue
		case s[0] == '#':
			report(start, "preprocessor directive reached the C parser, expected preprocessed input")
			for len(s) > 0 && s[0] != '\n' {
				step()
			}
			continue
		}
		n := 1
		if digit(s[0]) || s[0] == '.' && len(s) > 1 && digit(s[1]) {
			n = literal.NumberEnd(s, 0)
		} else if letter(s[0]) {
			for n < len(s) && (letter(s[n]) || digit(s[n])) {
				n++
			}
		} else if strings.HasPrefix(s, "<<=") || strings.HasPrefix(s, ">>=") || strings.HasPrefix(s, "...") {
			n = 3
		} else if len(s) >= 2 {
			switch s[:2] {
			case "==", "!=", "<=", ">=", "--", "++", "<<", ">>", "->", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "&&", "||":
				n = 2
			}
		}
		start.Text = s[:n]
		if digit(s[0]) || s[0] == '.' && n > 1 && digit(s[1]) {
			start.Text = literal.NumberText(start.Text)
			if len(start.Text) != n && raw != nil {
				raw[len(out)] = s[:n]
			}
			if !number.MatchString(start.Text) {
				report(start, "invalid numeric literal")
			}
		}
		if letter(s[0]) && !literal.ValidIdentifier(start.Text) {
			report(start, "invalid identifier")
		}
		out = append(out, start)
		s = s[n:]
		col += n
	}
	return append(out, Token{Line: line, Col: col, File: file, Source: source})
}

func (t Token) Identifier() bool {
	if t.Text == "" || !letter(t.Text[0]) || literal.Quote(t.Text) >= 0 {
		return false
	}
	switch t.Text {
	case "constexpr", "_Thread_local", "thread_local", "alignas", "alignof", "_BitInt", "_Decimal32", "_Decimal64", "_Decimal128", "typeof", "typeof_unqual", "nullptr", "_Atomic", "_Generic", "static_assert", "_Static_assert", "_Noreturn", "_Alignas", "_Alignof", "__djnz51_offsetof", "auto", "break", "case", "char", "const", "continue", "default", "do", "double", "else", "enum", "extern", "float", "__float24", "for", "goto", "if", "inline", "int", "__int24", "long", "register", "restrict", "return", "short", "signed", "sizeof", "static", "struct", "switch", "typedef", "union", "unsigned", "void", "volatile", "while", "bool", "true", "false", "_Bool", "_Complex", "_Imaginary":
		return false
	}
	return true
}
func (t Token) BooleanType() bool { return t.Text == "bool" || t.Text == "_Bool" }

func (t Token) IsString() bool {
	q := literal.Quote(t.Text)
	return q >= 0 && t.Text[q] == '"'
}

func (t Token) IsCharacter() bool {
	q := literal.Quote(t.Text)
	return q >= 0 && t.Text[q] == '\''
}
