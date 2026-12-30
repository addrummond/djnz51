package ir

import (
	"strings"
	"testing"
)

func TestInlineLinkage(t *testing.T) {
	const header = `
 static inline int local(void) { return 2; }
 inline int shared(void) { return 3; }
 `
	const external = `
 inline static int local(void) { return 5; }
 extern inline int shared(void) { return local(); }
 `
	const caller = header + `
 int result;
 void main(void) { result = shared() + local(); }
 `
	for _, units := range [][]Unit{pair(caller, external), pair(external, caller)} {
		prog, err := ParseUnits(units)
		if err != nil {
			t.Fatal(err)
		}
		m := newMachine(prog)
		if _, err = m.run("main"); err != nil || m.mem["result"] != 7 {
			t.Fatal(m.mem, err)
		}
	}
	m := newMachine(mustParseIR(t, caller))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 5 {
		t.Fatal(m.mem, err)
	}
	if _, err := ParseUnits(pair(external, caller+"extern int shared(void);")); err == nil || !strings.Contains(err.Error(), "duplicate definition") {
		t.Fatal(err)
	}
	for _, decl := range []string{"extern int shared(void);", "int inline extern shared(void);", "int shared(void);"} {
		mustParseIR(t, decl+caller)
		mustParseIR(t, caller+decl)
	}
}

func TestFunctionSpecifiers(t *testing.T) {
	mustParseIR(t, `
 _Noreturn static inline void halt(void);
 static void _Noreturn halt(void) { for(;;) {} }
 void main(void){ halt(); }
 `)
	for _, bad := range []string{
		"int _Noreturn n;",
		"int _Noreturn;", "int restrict n;", "void f(int restrict n);",
		"int f(void){ inline int local; return 0; }",
	} {
		if _, err := Parse([]byte(bad + " void main(void){}")); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestRestrictPointers(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 unsigned char a[2];
 unsigned char result;
 static inline void fill(unsigned char *restrict p) { p[1]=17; }
 unsigned char read(const unsigned char *);
 unsigned char read(const unsigned char p[restrict]) { return p[1]; }
 void main(void) { fill(a); result=read(a); }
 `))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 17 {
		t.Fatal(m.mem, err)
	}
	mustParseIR(t, `
 struct S { unsigned char *restrict field; };
 unsigned char *restrict p;
 void main(void){ unsigned char *restrict local; }
 `)
}
