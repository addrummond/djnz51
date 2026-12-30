package literal

import "strings"

// LogicalLine joins physical lines before comments or tokens are recognized.
// Only the final backslash of a physical line can participate in a splice.
// The second result is the last physical line consumed. Each removed
// newline contributes a byte offset, even for consecutive empty splices.
func LogicalLine(lines []string, index int) (string, int, []int) {
	var breaks []int
	if !strings.HasSuffix(lines[index], "\\") {
		return lines[index], index, nil
	}
	var out strings.Builder
	for strings.HasSuffix(lines[index], "\\") && index+1 < len(lines) {
		out.WriteString(strings.TrimSuffix(lines[index], "\\"))
		breaks = append(breaks, out.Len())
		index++
	}
	out.WriteString(lines[index])
	return out.String(), index, breaks
}
