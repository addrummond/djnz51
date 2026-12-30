package ir

import "strings"

func validAssertHandler(d declaration) bool {
	if !d.function || d.typ != Void || d.tag != "" || d.variadic || len(d.params) > 3 {
		return false
	}
	line := &sourceType{scalar: Uint}
	text := (&sourceType{scalar: Byte, source: plainChar, qualifiers: constPointer}).pointer()
	for k := range d.params {
		want := text
		if len(d.params) == 1 || k == 1 {
			want = line
		}
		if !unqualifiedValue(d.formalType(k).ctype).compatible(want) {
			return false
		}
	}
	return true
}

// The handler may be defined in a later unit. Bind ordinary calls after
// checking all units so string pooling and pointer specialization apply.
func (m *checkedModule) bindAssertions(errs *diagnostics) {
	d := m.assertHandler
	if d == nil {
		return
	}
	for _, x := range m.assertions {
		at := x.at
		call := &checkedExpr{kind: exCall, at: at, typ: Void, call: d}
		n := len(d.params)
		if n >= 2 {
			file := at.File[strings.LastIndexAny(at.File, `/\`)+1:]
			call.args = append(call.args, &checkedExpr{kind: exString, at: at, stringArg: []byte(file)})
		}
		if n >= 1 {
			if at.Line > 65535 {
				errs.report(at, "assertion line number %d exceeds unsigned int range", at.Line)
				continue
			}
			call.args = append(call.args, &checkedExpr{kind: exLiteral, at: at, typ: Uint, bits: uint64(at.Line)})
		}
		if n == 3 {
			call.args = append(call.args, &checkedExpr{kind: exString, at: at, stringArg: x.stringArg})
		}
		x.right = call
	}
}
