package ir

import (
	"strings"
	"testing"
)

func TestStdioProviders(t *testing.T) {
	const app = `int putchar(int); int getchar(void);
    int (*send)(int)=putchar;
    int result;
    void main(void) {result=send(getchar())+putchar(1);}`
	const drivers = `
    static int increment(int x){return x+1;}
    static int (*convert)(int)=increment;
    [[djnz51::putchar]] static int tx(int n){return convert(n);}
    [[djnz51::getchar]] int rx(void){return 39;}`
	for _, units := range [][]Unit{pair(app, drivers), pair(drivers, app)} {
		p, err := ParseUnits(units)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range p.Funcs {
			if stdioName(f.Name) {
				t.Fatal("unexpected stdio wrapper", f.Name)
			}
		}
		m := newMachine(p)
		if _, err := m.run("main"); err != nil {
			t.Fatal(err)
		}
		if m.mem["result"] != 42 {
			t.Fatal(m.mem)
		}
	}
}

func TestStdioDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"int putchar(int x){ return x; }", "reserved"},
		{"int getchar(void){ return 0; }", "reserved"},
		{"[[djnz51::putchar]] int tx(int);", "function definition"},
		{"[[djnz51::getchar]] int x;", "function definition"},
		{"[[djnz51::putchar(2)]] int tx(int x){ return x; }", "takes no arguments"},
		{"[[djnz51::putchar]] void tx(int x){}", "(int)"},
		{"[[djnz51::putchar]] int tx(unsigned x){return x;}", "(int)"},
		{"[[djnz51::putchar]] int tx(int *x){return 0;}", "(int)"},
		{"[[djnz51::putchar]] int tx(int x,...){return x;}", "(int)"},
		{"[[djnz51::getchar]] int rx(int x){ return x; }", "(void)"},
		{"[[djnz51::getchar]] unsigned rx(void){return 0;}", "(void)"},
		{"[[djnz51::getchar]] inline int rx(void){return 0;}", "storage"},
	} {
		err := CheckUnit(Unit{Source: []byte(tc.src)})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.src, err)
		}
	}
	for _, name := range []string{"getchar", "putchar"} {
		params, argument := "void", ""
		if name == "putchar" {
			params, argument = "int n", "42"
		}
		attr := "[[djnz51::" + name + "]]"
		def := attr + " static int port(" + params + "){return 0;}"
		if _, err := ParseUnits(pair(def+" void main(void){}", def)); err == nil || !strings.Contains(err.Error(), "multiple "+attr) {
			t.Fatal(err)
		}
		decl := "int " + name + "(" + params + ");"
		if _, err := Parse([]byte(decl + " void main(void){" + name + "(" + argument + ");}")); err == nil || !strings.Contains(err.Error(), "missing "+attr) {
			t.Fatal(err)
		}
		if _, err := Parse([]byte(decl + " void unused(void){" + name + "(" + argument + ");} void main(void){}")); err != nil {
			t.Fatal(err)
		}
	}
}
