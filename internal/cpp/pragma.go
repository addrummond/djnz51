package cpp

import (
	"fmt"
	"strings"

	"github.com/addrummond/djnz51/internal/literal"
)

func (p *processor) pragma(path, text string) error {
	fields := strings.Fields(text)
	if len(fields) == 1 && fields[0] == "once" {
		if p.once == nil {
			p.once = map[string]bool{}
		}
		p.once[path] = true
	}
	// Unrecognized pragmas are ignored. The floating environment is
	// fixed and contraction is never implicit.
	if len(fields) >= 2 && fields[0] == "STDC" {
		switch fields[1] {
		case "FP_CONTRACT", "FENV_ACCESS", "CX_LIMITED_RANGE":
			if len(fields) != 3 || fields[2] != "ON" && fields[2] != "OFF" && fields[2] != "DEFAULT" {
				return fmt.Errorf("#pragma %s", text)
			}
		}
	}
	return nil
}

// Process operators after macro expansion, including those constructed
// by stringification. Destringizing only unescapes quotes and backslashes.
func (p *processor) expandLine(path, file, line string, breaks []int) (string, error) {
	s, err := p.expandAt(line, breaks, file)
	if err != nil || !strings.Contains(s, "_Pragma") {
		return s, err
	}
	var out strings.Builder
	start := 0
	for i := 0; i < len(s); {
		end := tokenEnd(s, i)
		if s[i:end] != "_Pragma" {
			i = end
			continue
		}
		out.WriteString(s[start:i])
		p.line += strings.Count(s[start:i], "\n")
		operator := i
		out.WriteByte(' ')
		i = end
		next := func() string {
			for i < len(s) && space(s[i]) {
				i++
			}
			if i == len(s) {
				return ""
			}
			begin := i
			i = tokenEnd(s, i)
			return s[begin:i]
		}
		open := next()
		arg := next()
		close := next()
		if open == "" || arg == "" || close == "" {
			return "", errOpenMacro
		}
		if q := literal.Quote(arg); q > 0 {
			arg = arg[q:]
		}
		if open != "(" || len(arg) < 2 || arg[0] != '"' || arg[len(arg)-1] != '"' || close != ")" {
			return "", fmt.Errorf("expected _Pragma(string literal)")
		}
		body := strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(arg[1 : len(arg)-1])
		if err := p.pragma(path, body); err != nil {
			return "", err
		}
		lines := strings.Count(s[operator:i], "\n")
		p.line += lines
		out.WriteString(strings.Repeat("\n", lines))
		start = i
	}
	out.WriteString(s[start:])
	return out.String(), nil
}
