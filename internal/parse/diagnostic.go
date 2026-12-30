package parse

import "fmt"

// Diagnostic describes a lexical or syntactic error. At uses the presumed
// source file and line after processing any #line markers.
type Diagnostic struct {
	At      Token
	Message string
}

func (d Diagnostic) Error() string {
	return fmt.Sprintf("%s:%d:%d: %s", d.At.File, d.At.Line, d.At.Col, d.Message)
}

// ParseUnit returns the recovered tree and all diagnostics. Lexical
// errors precede errors attached to declarations and statements.
func (o Options) ParseUnit(src, file string) (*Unit, []Diagnostic) {
	var diagnostics []Diagnostic
	add := func(at Token, msg string) { diagnostics = append(diagnostics, Diagnostic{at, msg}) }
	unit := o.Parse(src, file, add)
	Inspect(unit, func(n Node) bool {
		switch v := n.(type) {
		case *Declaration:
			if v.Invalid != "" {
				add(v.At, v.Invalid)
			}
		case *Clause:
			if v.Message != "" {
				add(v.Err, v.Message)
			}
		}
		return true
	})
	return unit, diagnostics
}
