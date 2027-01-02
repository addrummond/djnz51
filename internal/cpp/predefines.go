package cpp

import (
	"fmt"
	"strings"
)

// ParseDefine implements the compiler's -D syntax, including bare names and
// reserved builtin names. Configuration can be checked before opening a unit.
func ParseDefine(define string) (string, string, error) {
	name, value, hasValue := strings.Cut(define, "=")
	if !identifier(name) || protected(name) {
		return "", "", fmt.Errorf("invalid macro definition %q", define)
	}
	if !hasValue {
		value = "1"
	}
	return name, value, nil
}

// SourceOptions are the build switches that affect predefined macros.
type SourceOptions struct {
	Threads          int
	C2D, Semihosting bool
}

// Predefines preserves driver order. User -D options follow device defaults,
// then the compiler selects the requested runtime providers.
func Predefines(device, user []string, opts SourceOptions) []string {
	defs := append(device, user...)
	if opts.C2D {
		defs = append(defs, "__DJNZ51_C2D=1")
	}
	if opts.Semihosting {
		defs = append(defs, "__DJNZ51_SEMIHOSTING=1")
	}
	if opts.Threads != 0 {
		defs = append(defs, fmt.Sprintf("__DJNZ51_THREADS=%d", opts.Threads))
	}
	return defs
}
