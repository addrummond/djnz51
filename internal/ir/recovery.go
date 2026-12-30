package ir

import "fmt"

const maxDiagnostics = 20

type diagnostics []error

func (d *diagnostics) report(t token, format string, args ...any) {
	if len(*d) >= maxDiagnostics {
		return
	}
	prefix := ""
	if t.File != "" {
		prefix = t.File + ":"
	}
	*d = append(*d, fmt.Errorf("%s%d:%d: %s", prefix, t.Line, t.Col, fmt.Sprintf(format, args...)))
}

// Report the first error until the checker resumes at a recovery point.
func (p *phaseContext) fail(t token, format string, args ...any) {
	if !p.failed {
		p.errors.report(t, format, args...)
		p.failed = true
	}
}
