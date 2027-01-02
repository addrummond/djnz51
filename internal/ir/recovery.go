package ir

import (
	"fmt"

	"github.com/addrummond/djnz51/internal/parse"
)

const maxDiagnostics = 20

// Diagnostic is a source error produced while reading or checking a unit.
type Diagnostic struct {
	At      parse.Token
	Message string
}

func (d Diagnostic) Error() string {
	prefix := ""
	if d.At.File != "" {
		prefix = d.At.File + ":"
	}
	return fmt.Sprintf("%s%d:%d: %s", prefix, d.At.Line, d.At.Col, d.Message)
}

type diagnostics []error

func (d *diagnostics) report(t token, format string, args ...any) {
	if len(*d) >= maxDiagnostics {
		return
	}
	*d = append(*d, Diagnostic{At: t, Message: fmt.Sprintf(format, args...)})
}

// Report the first error until the checker resumes at a recovery point.
func (p *phaseContext) fail(t token, format string, args ...any) {
	if !p.failed {
		p.errors.report(t, format, args...)
		p.failed = true
	}
}
