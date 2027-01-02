package cpp

import "fmt"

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
