// Package literal parses C tokens shared by the preprocessor and front end.
package literal

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Bytes decodes the contents of ordinary and UTF-8 literals. Numeric
// escapes specify individual bytes. Universal names specify code points.
func Bytes(s string) ([]byte, bool) {
	var data []byte
	for len(s) > 0 {
		if s[0] != '\\' {
			data = append(data, s[0])
			s = s[1:]
			continue
		}
		if len(s) < 2 {
			return nil, false
		}
		c := s[1]
		s = s[2:]
		switch c {
		case 'u', 'U':
			n := 4
			if c == 'U' {
				n = 8
			}
			if len(s) < n {
				return nil, false
			}
			v, err := strconv.ParseUint(s[:n], 16, 32)
			if err != nil || !utf8.ValidRune(rune(v)) || v < 0xa0 && v != '$' && v != '@' && v != '\x60' {
				return nil, false
			}
			data = utf8.AppendRune(data, rune(v))
			s = s[n:]
		case 'x', '0', '1', '2', '3', '4', '5', '6', '7':
			base, digits := 16, "0123456789abcdefABCDEF"
			if c != 'x' {
				base, digits = 8, "01234567"
				s = string(c) + s
			}
			n := 0
			for n < len(s) && (base == 16 || n < 3) && strings.ContainsRune(digits, rune(s[n])) {
				n++
			}
			v, err := strconv.ParseUint(s[:n], base, 8)
			if err != nil {
				return nil, false
			}
			data = append(data, byte(v))
			s = s[n:]
		default:
			k := strings.IndexByte("abfnrtv\\'\"?", c)
			if k < 0 {
				return nil, false
			}
			data = append(data, "\a\b\f\n\r\t\v\\'\"?"[k])
		}
	}
	return data, true
}

// Character packs bytes in source order into a target int. Only the
// last two bytes survive when the spelling is longer than 16 bits.
func Character(text string) (int16, bool) {
	if len(text) < 3 || text[0] != '\'' || text[len(text)-1] != '\'' {
		return 0, false
	}
	data, ok := Bytes(text[1 : len(text)-1])
	if !ok || len(data) == 0 {
		return 0, false
	}
	var v int16
	for _, b := range data {
		v = v<<8 | int16(b)
	}
	return v, true
}

// Integer returns the magnitude, radix and normalized suffix. Each caller
// selects the type using its own integer widths.
func Integer(text string) (uint64, int, string, bool) {
	digits := strings.TrimRight(text, "uUlL")
	suffix := text[len(digits):]
	if strings.Contains(suffix, "lL") || strings.Contains(suffix, "Ll") {
		return 0, 0, "", false
	}
	suffix = strings.ToLower(suffix)
	switch suffix {
	case "", "u", "l", "ul", "lu", "ll", "llu", "ull":
	default:
		return 0, 0, "", false
	}
	base := 10
	if len(digits) > 1 && digits[0] == '0' {
		switch digits[1] {
		case 'x', 'X':
			base, digits = 16, digits[2:]
		case 'b', 'B':
			base, digits = 2, digits[2:]
		default:
			base = 8
		}
	}
	v, err := strconv.ParseUint(digits, base, 64)
	return v, base, suffix, err == nil
}
