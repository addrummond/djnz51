package cpp

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/addrummond/djnz51/internal/literal"
)

// Tokens retain the presumed line until argument prescan. The hide set
// travels with a token across substitution and subsequent rescans.
type ppToken struct {
	text, gap string
	line      int
	newline   bool
	origin    uint32 // one-based spelling index during tracked preprocessing, in existing padding
	hide      []string
}

var errOpenMacro = errors.New("unterminated function macro invocation")

type literalError struct {
	line   int
	prefix []ppToken
}

func (e *literalError) Error() string { return "unterminated string or character literal" }

func tokenize(s string, line int) ([]ppToken, error) {
	return tokenizeAt(s, line, nil, nil)
}

func tokenizeAt(s string, line int, breaks []int, tokens []ppToken) ([]ppToken, error) {
	for i := 0; i < len(s); {
		start := i
		newline := false
		for i < len(s) && space(s[i]) {
			if s[i] == '\n' {
				line++
				newline = true
				start = i + 1
			}
			i++
		}
		if i == len(s) {
			break
		}
		// A splice changes the next token's location without adding
		// whitespace or splitting a token that spans the splice.
		for len(breaks) > 0 && breaks[0] <= i {
			line++
			breaks = breaks[1:]
		}
		end := tokenEnd(s, i)
		if _, literal, closed := literalTokenEnd(s, i); literal && !closed {
			return nil, &literalError{line, tokens}
		}
		tokens = append(tokens, ppToken{text: s[i:end], gap: s[start:i], line: line, newline: newline})
		i = end
	}
	return tokens, nil
}

// Keep token boundaries when the parser lexes the expanded text.
func spelling(tokens []ppToken, line int) string {
	var out strings.Builder
	prev := ""
	for i, t := range tokens {
		gap := t.gap
		if line != 0 && t.line > line {
			out.WriteString(strings.Repeat("\n", t.line-line))
			line = t.line
			prev = ""
		} else if line == 0 {
			if i == 0 {
				gap = ""
			}
		}
		if gap == "" && prev != "" && (prev == "/" && (t.text == "*" || t.text == "/") || prev == "." && t.text == "." || tokenEnd(prev+t.text, 0) != len(prev)) {
			gap = " "
		}
		out.WriteString(gap)
		out.WriteString(t.text)
		prev = t.text
	}
	return out.String()
}

func (p *processor) expand(text string) (string, error) {
	return p.expandAt(text, nil, "")
}

// Reuse top-level token storage between directive-delimited blocks in
// one translation unit. Recursive argument prescans have live callers
// and always start with private output. Release references to the block
// and its hide sets, and discard unusually large buffers.
func recycleTokens(tokens []ppToken) []ppToken {
	if cap(tokens) > 8192 {
		return nil
	}
	clear(tokens)
	return tokens[:0]
}

func (p *processor) expandAt(text string, breaks []int, file string) (string, error) {
	line := p.line
	tokens, err := tokenizeAt(text, line, breaks, p.input[:0])
	if err != nil {
		if loc, ok := err.(*literalError); ok {
			if p.trace != nil && file != "" {
				// The rest of this block is still being typed. Retain the
				// spellings and checked prefix for queries before the quote.
				p.trace.input(text, breaks, loc.prefix)
				result, _ := p.rescan(loc.prefix, 0, nil)
				p.line = loc.line
				return p.trace.partial(result, line), err
			}
			p.line = loc.line
		}
		return "", err
	}
	if p.trace != nil && file != "" {
		p.trace.input(text, breaks, tokens)
	}
	result, err := p.rescan(tokens, 0, p.result[:0])
	p.input = recycleTokens(tokens)
	if err != nil {
		if p.trace != nil && file != "" {
			return p.trace.partial(result, line), err
		}
		return "", err
	}
	if p.sources != nil && p.trace == nil && file != "" {
		p.recordConstants(file, result)
	}
	p.line = line
	end := line + len(breaks) + strings.Count(text, "\n")
	if len(result) > 0 {
		end -= result[len(result)-1].line
	} else {
		end -= line
	}
	expanded := spelling(result, line) + strings.Repeat("\n", end)
	if p.trace != nil && file != "" {
		p.trace.output(expanded, line, result)
	}
	p.result = recycleTokens(result)
	return expanded, nil
}

// Replacement lists are pushed ahead of the remaining input. Both the
// opening and closing parenthesis may come from a different list.
type stream [][]ppToken

func (s *stream) peek() string {
	if len(*s) == 0 {
		return ""
	}
	return (*s)[len(*s)-1][0].text
}
func (s *stream) pop() ppToken {
	i := len(*s) - 1
	a := (*s)[i]
	if len(a) == 1 {
		*s = (*s)[:i]
	} else {
		(*s)[i] = a[1:]
	}
	return a[0]
}

func (s *stream) arguments(m macro) ([][]ppToken, ppToken, error) {
	s.pop()
	var args [][]ppToken
	var arg []ppToken
	depth := 0
	for len(*s) > 0 {
		t := s.pop()
		switch t.text {
		case "(":
			depth++
		case ")":
			if depth == 0 {
				if len(arg) > 0 || len(args) > 0 || len(m.params) > 0 {
					args = append(args, arg)
				}
				if m.optional && len(args) == len(m.params)-1 {
					args = append(args, nil)
				}
				return args, t, nil
			}
			depth--
		case ",":
			if depth == 0 && (!m.variadic || len(args) < len(m.params)-1) {
				args = append(args, arg)
				arg = nil
				continue
			}
		}
		if len(arg) > 0 && t.newline {
			t.gap = " "
		}
		arg = append(arg, t)
	}
	return nil, ppToken{}, errOpenMacro
}

func (p *processor) rescan(input []ppToken, depth int, out []ppToken) ([]ppToken, error) {
	if len(input) == 0 {
		return out, nil
	}
	pending := stream{input}
	out = slices.Grow(out, len(input))
	for len(pending) > 0 {
		t := pending.pop()
		def, ok := p.macros[t.text]
		if !ok || def.fn && pending.peek() != "(" || slices.Contains(t.hide, t.text) {
			out = append(out, t)
			continue
		}
		m := *def
		p.line = t.line
		if depth+len(t.hide) >= maxExpansionDepth {
			return out, fmt.Errorf("macro expansion exceeded %d levels", maxExpansionDepth)
		}
		if t.text == "__LINE__" {
			t.text = strconv.Itoa(t.line)
			out = append(out, t)
			continue
		}
		hide := t.hide
		var args [][]ppToken
		if m.fn {
			var close ppToken
			var err error
			args, close, err = pending.arguments(m)
			if err != nil {
				return out, err
			}
			if len(args) != len(m.params) {
				return out, fmt.Errorf("macro %s expects %d arguments, got %d", t.text, len(m.params), len(args))
			}
			hide = nil
			for _, name := range t.hide {
				if slices.Contains(close.hide, name) {
					hide = append(hide, name)
				}
			}
		}
		hide = append(slices.Clone(hide), t.text)
		if m.tokens == nil && m.body != "" {
			var err error
			m.tokens, err = tokenize(m.body, 0)
			if err != nil {
				return out, err
			}
		}
		call := invocation{p: p, m: m, args: args, depth: depth}
		repl, err := call.substitute(m.tokens)
		if err != nil {
			return out, err
		}
		// Keep source tracking out of the compiler's replacement loop.
		if t.origin != 0 {
			for i := range repl {
				if repl[i].origin == 0 {
					repl[i].origin = t.origin
				}
			}
		}
		for i := range repl {
			repl[i].line = t.line
			if len(repl[i].hide) == 0 {
				repl[i].hide = hide
			} else {
				repl[i].hide = append(slices.Clone(repl[i].hide), hide...)
			}
		}
		if len(repl) > 0 {
			repl[0].gap = t.gap
			pending = append(pending, repl)
		}
	}
	return out, nil
}

// ConstantName returns a unique object macro for a byte literal at this
// presumed location. Conflicting spellings (including bare literals) cancel.
func (s *Sources) ConstantName(file string, line int, value byte) string {
	return s.constants[position{file, line}][value]
}

func (p *processor) recordConstants(file string, tokens []ppToken) {
	for _, t := range tokens {
		if t.text == "" || t.text[0] < '0' || t.text[0] > '9' {
			continue
		}
		v, err := strconv.ParseUint(literal.NumberText(strings.TrimRight(t.text, "uUlL")), 0, 8)
		if err != nil {
			continue
		}
		name := ""
		if len(t.hide) > 0 {
			first := t.hide[0]
			m := p.macros[first]
			if m != nil && !m.fn && strings.Trim(strings.TrimSpace(m.body), "() \t") == t.text {
				name = first
			}
		}
		if p.sources.constants == nil {
			p.sources.constants = map[position]map[byte]string{}
		}
		key := position{file, t.line}
		line := p.sources.constants[key]
		if line == nil {
			line = map[byte]string{}
			p.sources.constants[key] = line
		}
		if prev, ok := line[byte(v)]; ok && prev != name {
			name = ""
		}
		line[byte(v)] = name
	}
}
