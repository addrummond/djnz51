// Package literal parses C tokens shared by the preprocessor and front end.
package literal

import (
	"encoding/binary"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Quote returns the offset of the opening quote, or -1 for a nonliteral.
func Quote(s string) int {
	if len(s) > 0 && (s[0] == '"' || s[0] == '\'') {
		return 0
	}
	if len(s) > 1 && (s[0] == 'u' || s[0] == 'U' || s[0] == 'L') && (s[1] == '"' || s[1] == '\'') {
		return 1
	}
	if strings.HasPrefix(s, `u8"`) {
		return 2
	}
	return -1
}

// Bytes decodes ordinary and UTF-8 literals.
func Bytes(s string) ([]byte, bool) { return Encode(s, 1) }

// Encode produces target-order code units without the terminator. Numeric
// escapes name individual units, even when they are not Unicode scalars.
func Encode(s string, width int) ([]byte, bool) {
	var data []byte
	unit := func(v uint32) {
		switch width {
		case 1:
			data = append(data, byte(v))
		case 2:
			data = binary.LittleEndian.AppendUint16(data, uint16(v))
		case 4:
			data = binary.LittleEndian.AppendUint32(data, v)
		}
	}
	point := func(r rune) {
		if width == 1 {
			data = utf8.AppendRune(data, r)
			return
		}
		if width == 2 && r > 0xffff {
			hi, lo := utf16.EncodeRune(r)
			unit(uint32(hi))
			unit(uint32(lo))
			return
		}
		unit(uint32(r))
	}
	for len(s) > 0 {
		if s[0] != '\\' {
			if width == 1 {
				data = append(data, s[0])
				s = s[1:]
			} else {
				r, n := utf8.DecodeRuneInString(s)
				if r == utf8.RuneError && n == 1 {
					return nil, false
				}
				point(r)
				s = s[n:]
			}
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
			point(rune(v))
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
			v, err := strconv.ParseUint(s[:n], base, 8*width)
			if err != nil {
				return nil, false
			}
			unit(uint32(v))
			s = s[n:]
		default:
			k := strings.IndexByte("abfnrtv\\'\"?", c)
			if k < 0 {
				return nil, false
			}
			unit(uint32("\a\b\f\n\r\t\v\\'\"?"[k]))
		}
	}
	return data, true
}

// Character returns the value and code unit width. Ordinary constants
// pack bytes into a signed int. Wide constants use the last code unit.
func Character(text string) (uint64, int, bool) {
	q := Quote(text)
	if q < 0 || len(text) < q+3 || text[q] != '\'' || text[len(text)-1] != '\'' {
		return 0, 0, false
	}
	width := 1
	if q == 1 {
		width = 2
		if text[0] == 'U' {
			width = 4
		}
	}
	data, ok := Encode(text[q+1:len(text)-1], width)
	if !ok || len(data) == 0 {
		return 0, 0, false
	}
	switch width {
	case 2:
		return uint64(binary.LittleEndian.Uint16(data[len(data)-2:])), 2, true
	case 4:
		return uint64(binary.LittleEndian.Uint32(data[len(data)-4:])), 4, true
	}
	var v int16
	for _, b := range data {
		v = v<<8 | int16(b)
	}
	return uint64(v), 1, true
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
