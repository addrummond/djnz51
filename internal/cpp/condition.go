package cpp

import (
	"fmt"
	"math"
	"strings"

	"github.com/addrummond/djnz51/internal/literal"
)

func (p *processor) condition(raw string) (bool, error) {
	return p.conditionAt(raw, resources{}, "")
}

// Resolve defined and literal probes before macro expansion. A macro
// can also produce a probe during expansion.
func (p *processor) conditionAt(raw string, r resources, file string) (bool, error) {
	s, err := p.conditionOperators(raw, r, true)
	if err != nil {
		return false, err
	}
	// In #if all signed and unsigned values use intmax_t and uintmax_t.
	// Keep the L/UL constants from <stdint.h> without their C casts.
	if cast, ok := p.macros["__DJNZ51_LIMIT_CAST"]; ok {
		p.macros["__DJNZ51_LIMIT_CAST"] = &macro{fn: true, params: cast.params}
		defer func() { p.macros["__DJNZ51_LIMIT_CAST"] = cast }()
	}
	s, err = p.expand(s)
	if err != nil {
		return false, err
	}
	if strings.Contains(s, "__has_") {
		s, err = p.conditionOperators(s, r, false)
		if err != nil {
			return false, err
		}
	}
	c := predicate{rest: s}
	v := c.expr(1, 0, true)
	if c.err != nil {
		return false, c.err
	}
	if strings.TrimSpace(c.rest) != "" {
		return false, fmt.Errorf("unsupported #if condition")
	}
	if c.boolean != "" && p.warnings != nil {
		fmt.Fprintf(p.warnings, "%s:%d: warning: %s in preprocessor condition uses C23 rules. C11 treats both true and false as 0 without macro definitions. Use 1 or 0 for portability\n", file, p.line, c.boolean)
	}
	return v.bits != 0, nil
}

func (p *processor) conditionOperators(raw string, r resources, beforeExpansion bool) (string, error) {
	var b strings.Builder
	for len(raw) > 0 {
		end := tokenEnd(raw, 0)
		word := raw[:end]
		raw = raw[end:]
		if word == "__has_embed" || word == "__has_include" {
			arg, rest, err := embedGroup(strings.TrimSpace(raw))
			if err != nil {
				return "", err
			}
			v := "0"
			if word == "__has_include" {
				var path string
				path, _, err = p.header(r, arg, true)
				if path != "" {
					v = "1"
				}
			} else {
				v, err = p.embed(r, arg, true)
			}
			if err != nil {
				return "", err
			}
			b.WriteString(" " + v + " ")
			raw = rest
			continue
		}
		if !beforeExpansion || word != "defined" {
			b.WriteString(word)
			continue
		}
		raw = strings.TrimSpace(raw)
		var parens bool
		raw, parens = strings.CutPrefix(raw, "(")
		name, tail := takeWord(strings.TrimSpace(raw))
		if !identifier(name) {
			return "", fmt.Errorf("expected macro name after defined")
		}
		raw = tail
		if parens {
			var ok bool
			raw, ok = strings.CutPrefix(strings.TrimSpace(raw), ")")
			if !ok {
				return "", fmt.Errorf("expected ) after defined(%s", name)
			}
		}
		if _, ok := p.macros[name]; ok {
			b.WriteString(" 1 ")
		} else {
			b.WriteString(" 0 ")
		}
	}
	return b.String(), nil
}

func takeWord(s string) (string, string) {
	n := 0
	for n < len(s) && identifierByte(s[n]) {
		n++
	}
	return s[:n], s[n:]
}

// Preprocessing arithmetic uses a single wide signed/unsigned pair,
// independent of the 16-bit int used to compile target code.
type ppValue struct {
	bits     uint64
	unsigned bool
}

func truth(b bool) ppValue {
	if b {
		return ppValue{bits: 1}
	}
	return ppValue{}
}

type predicate struct {
	boolean string
	rest    string
	err     error
}

func (c *predicate) fail(reason string) ppValue {
	if c.err == nil {
		c.err = fmt.Errorf("%s in #if condition", reason)
	}
	return ppValue{}
}

func (c *predicate) next() string {
	c.rest = strings.TrimLeft(c.rest, " \t\r\n\v\f")
	if c.rest == "" {
		return ""
	}
	if len(c.rest) > 1 {
		switch c.rest[:2] {
		case "==", "!=", "&&", "||", "<<", ">>", "<=", ">=", "++", "--":
			return c.rest[:2]
		}
	}
	return c.rest[:tokenEnd(c.rest, 0)]
}

func (c *predicate) take(t string) bool {
	if c.next() != t {
		return false
	}
	c.rest = c.rest[len(t):]
	return true
}

var precedence = map[string]int{
	"?": 1, "||": 2, "&&": 3, "|": 4, "^": 5, "&": 6, "==": 7, "!=": 7,
	"<": 8, "<=": 8, ">": 8, ">=": 8, "<<": 9, ">>": 9, "+": 10, "-": 10,
	"*": 11, "/": 11, "%": 11,
}

// In a skipped arm parse all tokens and retain its type for ?: conversions,
// but suppress evaluation errors such as division by zero.
func (c *predicate) expr(min, depth int, live bool) ppValue {
	if depth > maxExpansionDepth {
		return c.fail("excessive nesting")
	}
	x := c.atom(depth, live)
	for c.err == nil {
		op := c.next()
		prec := precedence[op]
		if prec < min {
			break
		}
		c.rest = c.rest[len(op):]
		if op == "?" {
			yes := c.expression(depth+1, live && x.bits != 0)
			if !c.take(":") {
				return c.fail("missing ':'")
			}
			no := c.expr(1, depth+1, live && x.bits == 0)
			if x.bits != 0 {
				x = yes
			} else {
				x = no
			}
			x.unsigned = yes.unsigned || no.unsigned
			continue
		}
		eval := live && (op != "&&" || x.bits != 0) && (op != "||" || x.bits == 0)
		y := c.expr(prec+1, depth+1, eval)
		x = c.binary(op, x, y, live)
	}
	return x
}

func (c *predicate) atom(depth int, live bool) ppValue {
	tok := c.next()
	c.rest = c.rest[len(tok):]
	switch tok {
	case "(":
		v := c.expression(depth+1, live)
		if !c.take(")") {
			return c.fail("missing ')'")
		}
		return v
	case "!", "~", "+", "-":
		v := c.expr(12, depth+1, live)
		switch tok {
		case "!":
			return truth(v.bits == 0)
		case "~":
			v.bits = ^v.bits
		case "-":
			if live && !v.unsigned && int64(v.bits) == math.MinInt64 {
				return c.fail("signed overflow")
			}
			v.bits = -v.bits
		}
		return v
	}
	if identifier(tok) {
		if c.boolean == "" && (tok == "true" || tok == "false") {
			c.boolean = tok
		}
		return truth(tok == "true")
	}
	if q := literal.Quote(tok); q >= 0 && tok[q] == '\'' {
		v, width, ok := literal.Character(tok)
		if !ok {
			return c.fail("invalid character constant")
		}
		return ppValue{bits: v, unsigned: width > 1}
	}
	v, base, suffix, ok := literal.Integer(literal.NumberText(tok))
	unsigned := strings.Contains(suffix, "u") || base != 10 && v > math.MaxInt64
	if !ok || !unsigned && v > math.MaxInt64 {
		return c.fail("invalid integer or missing operand")
	}
	return ppValue{v, unsigned}
}

func (c *predicate) binary(op string, x, y ppValue, live bool) ppValue {
	a, b := x.bits, y.bits
	u := x.unsigned || y.unsigned
	if !live {
		a, b = 0, 1
	}
	var v uint64
	switch op {
	case "&&":
		return truth(a != 0 && b != 0)
	case "||":
		return truth(a != 0 || b != 0)
	case "==":
		return truth(a == b)
	case "!=":
		return truth(a != b)
	case "<", ">", "<=", ">=":
		if !u {
			a ^= 1 << 63
			b ^= 1 << 63
		}
		switch op {
		case "<":
			return truth(a < b)
		case ">":
			return truth(a > b)
		case "<=":
			return truth(a <= b)
		default:
			return truth(a >= b)
		}
	case "&":
		v = a & b
	case "|":
		v = a | b
	case "^":
		v = a ^ b
	case "<<", ">>":
		if b >= 64 {
			return c.fail("invalid shift count")
		}
		u = x.unsigned
		if op == "<<" {
			if !u && a > math.MaxInt64>>b {
				return c.fail("invalid signed shift")
			}
			v = a << b
		} else if u {
			v = a >> b
		} else {
			v = uint64(int64(a) >> b)
		}
	case "+":
		v = a + b
		if !u && int64((a^v)&(b^v)) < 0 {
			return c.fail("signed overflow")
		}
	case "-":
		v = a - b
		if !u && int64((a^b)&(a^v)) < 0 {
			return c.fail("signed overflow")
		}
	case "*":
		v = a * b
		if !u && b != 0 && (int64(a) == math.MinInt64 && int64(b) == -1 || int64(v)/int64(b) != int64(a)) {
			return c.fail("signed overflow")
		}
	case "/", "%":
		if b == 0 {
			return c.fail("division by zero")
		}
		if !u && int64(a) == math.MinInt64 && int64(b) == -1 {
			return c.fail("signed overflow")
		}
		switch {
		case u && op == "/":
			v = a / b
		case u:
			v = a % b
		case op == "/":
			v = uint64(int64(a) / int64(b))
		default:
			v = uint64(int64(a) % int64(b))
		}
	}
	return ppValue{v, u}
}

// A parenthesized expression and the middle operand of ?: can contain
// comma operators only when the constant expression skips evaluation.
func (c *predicate) expression(depth int, live bool) ppValue {
	v := c.expr(1, depth, live)
	for !live && c.err == nil && c.take(",") {
		v = c.expr(1, depth, live)
	}
	return v
}
