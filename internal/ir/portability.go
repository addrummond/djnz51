package ir

import (
	"fmt"
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/parse"
)

// Keep extensions available while diagnosing C11 constraints at user
// sites. Bundled headers use the compiler's native dialect.
func (p *frontend) extension(at token, message string) {
	if !strings.HasPrefix(at.Source, "<djnz51/") {
		p.warn(at, message)
	}
}

func (m *checkedModule) warnInline(at token, unit, name, message string) {
	if strings.HasPrefix(at.Source, "<djnz51/") {
		return
	}
	if at.File == "" {
		at.File = unit
	}
	m.warn(at, fmt.Sprintf("%s. Add [[djnz51::extended_inline]] to the definition of %q to silence this warning", message, name))
}

func (p *frontend) warn(at token, message string) {
	if p.failed || p.module == nil {
		return
	}
	if at.File == "" {
		at.File = p.unitName
	}
	dst := p.module
	if p.inlineDiagnostics != nil {
		dst = p.inlineDiagnostics
	}
	dst.warn(at, message)
}

func (m *checkedModule) warn(at token, message string) {
	file := at.File
	if file != "" {
		file += ":"
	}
	w := fmt.Sprintf("%s%d:%d: warning: %s", file, at.Line, at.Col, message)
	if !slices.Contains(m.warnings, w) {
		m.warnings = append(m.warnings, w)
	}
}

// A conditional compilation guard can remove the whole body. Leave
// compact idle loops and polling of device status registers alone.
func (c *bodyChecker) checkEmptyLoop(n *parse.Stmt, test *checkedExpr) {
	b := n.Body
	if b == nil || b.Kind != parse.StmtBlock || len(b.Items) != 0 || b.End.Line <= b.At.Line+1 {
		return
	}
	if n.Kind == parse.StmtFor && !n.Step.Empty {
		return
	}
	if !n.Condition.Empty && (test == nil || test.kind != exLiteral || test.bits == 0) {
		return
	}
	for _, line := range c.model.Skipped[b.At.File] {
		if line > b.At.Line && line < b.End.Line {
			c.warn(b.At, "empty infinite loop after preprocessing, check conditional compilation")
			return
		}
	}
}
