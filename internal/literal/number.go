package literal

import "strings"

func decimal(c byte) bool { return '0' <= c && c <= '9' }

func numberChar(c byte) bool {
	return decimal(c) || c == '_' || c >= 128 || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// NumberEnd scans a preprocessing number starting with a digit or .digit.
// Keep the original spelling through macro substitution and stringification.
func NumberEnd(s string, start int) int {
	i := start + 1
	for i < len(s) {
		c := s[i]
		switch {
		case numberChar(c) || c == '.':
			i++
		case c == '\'' && i+1 < len(s) && numberChar(s[i+1]):
			i += 2
		case (c == '+' || c == '-') && strings.ContainsRune("eEpP", rune(s[i-1])):
			i++
		default:
			return i
		}
	}
	return i
}

// NumberText removes separators only between digits. Leave an invalid
// spelling intact for the integer or floating constant parser to reject.
func NumberText(s string) string {
	if !strings.Contains(s, "'") {
		return s
	}
	hex := strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X")
	digit := func(c byte) bool { return decimal(c) || hex && ('a' <= c && c <= 'f' || 'A' <= c && c <= 'F') }
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case 'p', 'P':
			hex = false
		case '\'':
			if i == 0 || i+1 == len(s) || !digit(s[i-1]) || !digit(s[i+1]) {
				return s
			}
		}
	}
	return strings.ReplaceAll(s, "'", "")
}
