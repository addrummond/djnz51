package literal

import (
	"strings"
	"unicode/utf8"
)

// IdentifierNames gives escaped and UTF-8 identifiers the same spelling
// before macro lookup. Quoted escapes belong to the literal decoder.
// Invalid escapes remain visible to the lexer for diagnostics.
func IdentifierNames(s string) string {
	return IdentifierNamesAt(s, nil)
}

// IdentifierNamesAt keeps splice offsets aligned with normalized spelling.
func IdentifierNamesAt(s string, breaks []int) string {
	if !strings.Contains(s, "\\u") && !strings.Contains(s, "\\U") {
		return s
	}
	var out strings.Builder
	start := 0
	for i := 0; i < len(s); i++ {
		if decimal(s[i]) && (i == 0 || !numberChar(s[i-1])) {
			i = NumberEnd(s, i) - 1
			continue
		}
		switch s[i] {
		case '"', '\'':
			quote := s[i]
			for i++; i < len(s) && s[i] != quote && s[i] != '\n'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case '\\':
			if i+1 >= len(s) || s[i+1] != 'u' && s[i+1] != 'U' {
				continue
			}
			n := 6
			if s[i+1] == 'U' {
				n = 10
			}
			if i+n > len(s) {
				continue
			}
			data, ok := Bytes(s[i : i+n])
			if !ok || len(data) < 2 {
				continue
			}
			for len(breaks) > 0 && breaks[0] <= i+n {
				breaks[0] = out.Len() + min(breaks[0]-start, i-start+len(data))
				breaks = breaks[1:]
			}
			out.WriteString(s[start:i])
			out.Write(data)
			i += n - 1
			start = i + 1
		}
	}
	if start == 0 {
		return s
	}
	for j := range breaks {
		breaks[j] -= start - out.Len()
	}
	out.WriteString(s[start:])
	return out.String()
}

// C11 Annex D. Combining marks in D.2 require a preceding character.
func ValidIdentifier(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for i, r := range s {
		if r < 128 {
			continue
		}
		if i == 0 && (0x300 <= r && r <= 0x36f || 0x1dc0 <= r && r <= 0x1dff || 0x20d0 <= r && r <= 0x20ff || 0xfe20 <= r && r <= 0xfe2f) {
			return false
		}
		if r >= 0x10000 && r <= 0xefffd && r&0xffff <= 0xfffd {
			continue
		}
		valid := false
		for _, pair := range [...][2]rune{
			{0xa8, 0xa8}, {0xaa, 0xaa}, {0xad, 0xad}, {0xaf, 0xaf}, {0xb2, 0xb5},
			{0xb7, 0xba}, {0xbc, 0xbe}, {0xc0, 0xd6},
			{0xd8, 0xf6}, {0xf8, 0x167f}, {0x1681, 0x180d}, {0x180f, 0x1fff},
			{0x200b, 0x200d}, {0x202a, 0x202e}, {0x203f, 0x2040}, {0x2054, 0x2054},
			{0x2060, 0x218f}, {0x2460, 0x24ff}, {0x2776, 0x2793}, {0x2c00, 0x2dff},
			{0x2e80, 0x2fff}, {0x3004, 0x3007}, {0x3021, 0x302f}, {0x3031, 0xd7ff},
			{0xf900, 0xfd3d}, {0xfd40, 0xfdcf}, {0xfdf0, 0xfe44}, {0xfe47, 0xfffd},
		} {
			if pair[0] <= r && r <= pair[1] {
				valid = true
				break
			}
		}
		if !valid {
			return false
		}
	}
	return true
}
