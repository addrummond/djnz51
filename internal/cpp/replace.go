package cpp

import (
	"fmt"
	"slices"
	"strings"
)

// Use longest-match punctuation so ## joins complete preprocessing
// tokens, including operators supplied directly in the replacement list.
func punctuatorEnd(s string, i int) int {
	if len(s)-i >= 3 {
		switch s[i : i+3] {
		case "<<=", ">>=", "...":
			return i + 3
		}
	}
	if len(s)-i >= 2 {
		switch s[i : i+2] {
		case "->", "++", "--", "<<", ">>", "<=", ">=", "==", "!=", "&&", "||", "*=", "/=", "%=", "+=", "-=", "&=", "^=", "|=", "##":
			return i + 2
		}
	}
	return i + 1
}

func literalTokenEnd(s string, i int) (end int, literal, closed bool) {
	if i >= len(s) {
		return i, false, false
	}
	if strings.HasPrefix(s[i:], `u8"`) {
		i += 2
	} else if i+1 < len(s) && (s[i] == 'L' || s[i] == 'u' || s[i] == 'U') && (s[i+1] == '"' || s[i+1] == '\'') {
		i++
	} else if s[i] != '"' && s[i] != '\'' {
		return i, false, false
	}
	quote := s[i]
	i++
	for i < len(s) {
		if s[i] == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		if s[i] == quote {
			return i + 1, true, true
		}
		i++
	}
	return len(s), true, false
}

func tokenEnd(s string, i int) int {
	if end, ok, _ := literalTokenEnd(s, i); ok {
		return end
	}
	ch := s[i]
	switch {
	case identifierStart(ch):
		i++
		for i < len(s) && identifierByte(s[i]) {
			i++
		}
	case ch >= '0' && ch <= '9' || ch == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
		i = scanPPNumber(s, i)
	default:
		return punctuatorEnd(s, i)
	}
	return i
}

func pasteWord(word string) bool {
	return len(word) > 0 && !space(word[0]) && tokenEnd(word, 0) == len(word)
}

func space(b byte) bool {
	return b == '\n' || b == ' ' || b == '\t' || b == '\v' || b == '\f' || b == '\r'
}

// Arguments are trimmed and comments have been replaced with spaces.
// Collapse only inter-token whitespace, preserving literal contents.
func stringify(arg string) string {
	var out strings.Builder
	out.WriteByte('"')
	for i := 0; i < len(arg); {
		if space(arg[i]) {
			out.WriteByte(' ')
			for i < len(arg) && space(arg[i]) {
				i++
			}
			continue
		}
		end := tokenEnd(arg, i)
		if _, ok, _ := literalTokenEnd(arg, i); ok {
			for ; i < end; i++ {
				if arg[i] == '"' || arg[i] == '\\' {
					out.WriteByte('\\')
				}
				out.WriteByte(arg[i])
			}
		} else {
			out.WriteString(arg[i:end])
			i = end
		}
	}
	out.WriteByte('"')
	return out.String()
}

// Return the closing parenthesis of a validated __VA_OPT__ group.
func optionalEnd(body []ppToken) int {
	if len(body) < 2 || body[1].text != "(" {
		return -1
	}
	depth := 0
	for i := 1; i < len(body); i++ {
		switch body[i].text {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func (m *macro) validate(body []ppToken, nested bool) error {
	for i := 0; i < len(body); i++ {
		switch body[i].text {
		case "##":
			if i == 0 || i+1 == len(body) || body[i-1].text == "##" {
				return fmt.Errorf("misplaced ##")
			}
		case "#":
			if m.fn && (i+1 == len(body) || !slices.Contains(m.params, body[i+1].text) && body[i+1].text != "__VA_OPT__") {
				return fmt.Errorf("expected macro parameter after #")
			}
		case "__VA_ARGS__":
			if !m.variadic {
				return fmt.Errorf("__VA_ARGS__ requires a variadic macro")
			}
		case "__VA_OPT__":
			end := optionalEnd(body[i:])
			if !m.variadic || nested || end < 0 {
				return fmt.Errorf("invalid __VA_OPT__ group")
			}
			m.optional = true
			if err := m.validate(body[i+2:i+end], true); err != nil {
				return err
			}
			i += end
		}
	}
	return nil
}

type invocation struct {
	p              *processor
	m              macro
	args, expanded [][]ppToken
	depth          int
}

func (c *invocation) argument(k int) ([]ppToken, error) {
	if c.expanded == nil {
		c.expanded = make([][]ppToken, len(c.args))
	}
	if c.expanded[k] == nil {
		a, err := c.p.rescan(c.args[k], c.depth+1, nil)
		if err != nil {
			return nil, err
		}
		if a == nil {
			a = []ppToken{}
		}
		c.expanded[k] = a
	}
	return c.expanded[k], nil
}

// Substitute each operand before joining boundary tokens. An empty operand
// is a placemarker, so a paste never reaches past it to an unrelated token.
func (c *invocation) substitute(body []ppToken) ([]ppToken, error) {
	var out []ppToken
	paste, empty := false, false
	for i := 0; i < len(body); i++ {
		t := body[i]
		if t.text == "##" {
			paste = true
			continue
		}
		quote := c.m.fn && t.text == "#"
		if quote {
			i++
		}
		word := body[i].text
		var part []ppToken
		var err error
		if word == "__VA_OPT__" {
			end := i + optionalEnd(body[i:])
			tail, e := c.argument(len(c.args) - 1)
			if e != nil {
				return nil, e
			}
			if len(tail) > 0 {
				part, err = c.substitute(body[i+2 : end])
			}
			i = end
		} else if k := slices.Index(c.m.params, word); k >= 0 {
			if quote || paste || i+1 < len(body) && body[i+1].text == "##" {
				part = c.args[k]
			} else {
				part, err = c.argument(k)
			}
		} else {
			part = body[i : i+1]
		}
		if err != nil {
			return nil, err
		}
		if quote {
			t.text = stringify(spelling(part, 0))
			part = []ppToken{t}
		}
		if len(part) == 0 {
			if !paste {
				empty = true
			}
			paste = false
			continue
		}
		if paste && !empty {
			last := &out[len(out)-1]
			last.text += part[0].text
			if !pasteWord(last.text) {
				return nil, fmt.Errorf("invalid token paste %q", last.text)
			}
			last.hide = nil
			out = append(out, part[1:]...)
		} else {
			start := len(out)
			out = append(out, part...)
			out[start].gap = t.gap
		}
		empty, paste = false, false
	}
	return out, nil
}
