package ir

import (
	"testing"

	"github.com/addrummond/djnz51/internal/parse"
)

// Compare the constructors from the identifier outwards. The grouped
// and abstract forms must have the same binding as the named forms.
func TestDeclaratorBinding(t *testing.T) {
	for _, tc := range []struct {
		src, want string
		ctx       declContext
	}{
		{"*a[3]", "[3]*i", namedDecl},
		{"(*a)[3]", "*[3]i", namedDecl},
		{"(*(*p)[4])[3]", "*[4]*[3]i", namedDecl},
		{"(*(*f)(void))[3]", "*()*[3]i", namedDecl},
		{"(*(*)(void))[3]", "*()*[3]i", abstractDecl},
		{"*const (*(foo)[15][2])(int)", "[15][2]*()*ci", namedDecl},
		{"*volatile *const *p", "**c*vi", namedDecl},
	} {
		var diag diagnostics
		p := frontend{phaseContext: phaseContext{errors: &diag}}
		r := parse.Parser{Tokens: diag.lex(tc.src, "decl.c")}
		decl := r.Declarator(tc.ctx)
		typ, _ := p.composeType(declaration{typ: Int}, decl)
		var got string
		for n := typ; n != nil; n = n.element {
			switch n.kind {
			case cArray:
				got += "[" + n.op.Bound.At.Text + "]"
			case cFunction:
				got += "()"
			case cPointer:
				got += "*"
				if n.qualifiers.constant() {
					got += "c"
				}
				if n.qualifiers.volatile() {
					got += "v"
				}
			case cScalar:
				got += "i"
			}
		}
		if p.failed || r.Message != "" || r.Peek().Text != "" || got != tc.want {
			t.Errorf("%s produced %q, want %q", tc.src, got, tc.want)
		}
	}
}
