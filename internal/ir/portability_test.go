package ir

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
)

func TestC11ExtensionDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`unsigned char *text="abc";`, "unsigned char pointer"},
		{`const char *text="abc";`, ""},
		{"_Static_assert(1);", "requires a message"},
		{"inline int f(void){static const int *p;return p!=0;}", "modifiable static"},
		{"inline int value=2;", "inline only on functions"},
		{"static inline int value;", "inline only on functions"},
		{"int f(...){return 7;}", "parameter before ..."},
		{"inline int f(void){static int n;return ++n;}", "modifiable static"},
		{"static int n; inline int f(void){return n;}", "internal linkage"},
		{"static int g(void){return 1;} inline int f(void){return g();}", "internal linkage"},
		{"static inline int f(void){static int n;return ++n;}", ""},
		{"inline int f(void){static const int n=2;return n;}", ""},
		{"static int n; inline int f(int n){return n;}", ""},
		{"inline int f(void){static int n;return ++n;} extern int f(void);", ""},
		{"extern inline int f(void){static int n;return ++n;}", ""},
	} {
		t.Run(tc.src, func(t *testing.T) {
			prog := mustParseIR(t, tc.src+" void main(void){}")
			checkAccessWarning(t, prog, tc.want, "")
		})
	}
}

func TestInlineDiagnosticWithExternalDefinition(t *testing.T) {
	prog, err := ParseUnits([]Unit{
		{Name: "a.c", Source: []byte("inline int f(void){static int n;return ++n;} void main(void){f();}")},
		{Name: "b.c", Source: []byte("int f(void){return 1;}")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(prog.Warnings) != 1 || !strings.Contains(prog.Warnings[0], "a.c:1:") || !strings.Contains(prog.Warnings[0], "modifiable static") {
		t.Fatal(prog.Warnings)
	}
}

func TestVariadicExtensionDiagnostic(t *testing.T) {
	src, err := cpp.ProcessSource("args.c", []byte(`
#include <stdlib.h>
#include <stdarg.h>
void f(int n,...) {va_list ap; va_start(ap); va_end(ap);}
void main(void){f(1);}`), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkAccessWarning(t, mustParseIR(t, string(src)), "final named parameter in va_start", "args.c:4:")
}

func TestInlineIntent(t *testing.T) {
	const marker = "[[djnz51::extended_inline]] "
	for _, tc := range []struct{ name, src, want string }{
		{"variable", "inline int x; void main(void){x=1;}", "inline only on functions"},
		{"static local", "inline int f(void){static int n;return ++n;} void main(void){}", "modifiable static"},
		{"private reference", "inline int f(void){return helper();} void main(void){}", "internal linkage"},
		{"shared", "inline int f(void){return 42;} void main(void){f();}", "without a separate external definition"},
		{"hot", "[[djnz51::hot]] inline int f(void){return 42;} void main(void){f();}", "without a separate external definition"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const prefix = "static int helper(void){return 42;}\n"
			p := mustParseIR(t, prefix+tc.src)
			checkAccessWarning(t, p, tc.want, "2:")
			if !strings.Contains(p.Warnings[0], marker) {
				t.Fatal(p.Warnings)
			}
			q := mustParseIR(t, prefix+marker+tc.src)
			checkAccessWarning(t, q, "", "")
		})
	}
	p := mustParseIR(t, marker+`inline int f(void){static int n; _Static_assert(1);return ++n;}
	inline int g(void){return f();}
	void main(void){g();}`)
	if len(p.Warnings) != 2 || !strings.Contains(p.Warnings[0], "requires a message") || !strings.Contains(p.Warnings[1], `function "g"`) {
		t.Fatal(p.Warnings)
	}
}

func TestSharedInlineWarning(t *testing.T) {
	const def = "inline int f(void){return 42;}"
	for _, tc := range []struct{ name, a, b, want string }{
		{"used across units", def, "int f(void); void main(void){f();}", "without a separate external definition"},
		{"unused", def, "void main(void){}", ""},
		{"unevaluated", def + "void main(void){(void)sizeof(f());}", "", ""},
		{"external", def + "void main(void){f();}", "int f(void){return 1;}", ""},
		{"later extern", def + " extern int f(void);void main(void){f();}", "", ""},
		{"internal", "static " + def + "void main(void){f();}", "", ""},
		{"address", def + "int (*ptr)(void)=f;void main(void){}", "", "without a separate external definition"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, units := range [][]Unit{sharingUnits(tc.a, tc.b), sharingUnits(tc.b, tc.a)} {
				p, err := ParseUnits(units)
				if err != nil {
					t.Fatal(err)
				}
				checkAccessWarning(t, p, tc.want, "")
			}
		})
	}
}

func TestExtendedInlineConstraints(t *testing.T) {
	const marker = "[[djnz51::extended_inline]] "
	for _, decl := range []string{"int a;", "int f(void){return 0;}", "inline int f(void);", "typedef int T;", marker + "inline int a;"} {
		if _, err := Parse([]byte(marker + decl + "void main(void){}")); err == nil || !strings.Contains(err.Error(), "extended_inline") {
			t.Errorf("%s: %v", decl, err)
		}
	}
	for _, decl := range []string{"[[djnz51::extended_inline(1)]] inline int a;", "inline int f(void) " + marker + "{return 0;}"} {
		if _, err := Parse([]byte(decl + "void main(void){}")); err == nil || !strings.Contains(err.Error(), "extended_inline") {
			t.Errorf("%s: %v", decl, err)
		}
	}
	_, err := ParseUnits(sharingUnits(marker+"inline int f(void){return 1;} void main(void){f();}", marker+"inline int f(void){return 2;}"))
	if err == nil || !strings.Contains(err.Error(), "inconsistent inline definition") {
		t.Fatal(err)
	}
}

func TestSharedInlineHeaderIntent(t *testing.T) {
	for _, tc := range []struct {
		marker   string
		warnings int
	}{{"", 2}, {"[[djnz51::extended_inline]] ", 0}} {
		header := "#line 1 \"counter.h\"\n" + tc.marker + "inline int next(void){static int count;return ++count;}\n"
		p, err := ParseUnits(sharingUnits(header+"int other(void);int result;void main(void){result=next();result+=other();}", header+"int other(void){return next();}"))
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Warnings) != tc.warnings {
			t.Errorf("marker %q: %v", tc.marker, p.Warnings)
		}
		m := newMachine(p)
		if _, err := m.run("main"); err != nil || m.mem["result"] != 3 {
			t.Fatalf("shared counter: result=%d err=%v", m.mem["result"], err)
		}
	}
}
