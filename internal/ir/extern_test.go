package ir

import (
	"strings"
	"testing"
)

func TestExternLinkage(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		units := pair(`
 extern int rows[][2];
 int transform();
 int result;
 void main(void){
   extern int counter;
   extern int fetch(int);
   counter=7;
   rows[1][1]=transform((unsigned char)250);
   result=fetch(rows[1][1]);
 }`, `
 int counter;
 int rows[3][2];
 int transform(int x){return x+counter;}
 int fetch(int n){return n+sizeof(rows);}
 `)
		if reverse {
			units[0], units[1] = units[1], units[0]
		}
		prog, err := ParseUnits(units)
		if err != nil {
			t.Fatal(err)
		}
		m := newMachine(prog)
		if _, err = m.run("main"); err != nil {
			t.Fatal(err)
		}
		if m.mem["result"] != 269 {
			t.Fatal(m.mem)
		}
	}
}

func TestExternDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, why string }{
		{"void main(void){int f(int);} long f(int x){return x;}", "conflicting"},
		{"void main(void){static int f(int);}", "invalid block function"},
		{"void main(void){for(int f(void);;) break;}", "invalid block function"},
		{"void main(void){{int f(void);} f();}", "not a declared function"},
		{"void main(void){{extern int x;} x=3;} int x;", "undeclared object"},
		{"void main(void){extern int x;} long x;", "conflicting"},
		{"void main(void){int x; extern int x;}", "conflicting"},
		{"void main(void){extern const char a[]={1};}", "block extern"},
		{"extern int a[]; int a; void main(void){}", "conflicting"},
		{"extern int a[][2]; int a[2][3]; void main(void){}", "conflicting"},
		{"extern int a[]; void main(void){int n=sizeof a;} int a[2];", "incomplete"},
		{"int f(); int f(char x){return x;} void main(void){}", "conflicting"},
		{"int f(); int f(int x,...){return x;} void main(void){}", "conflicting"},
		{"int f(); void main(void){f(1L);} int f(int n){return n;}", "conflicting"},
		{"int f(void); int f(int n){return n;} void main(void){}", "conflicting"},
		{"int f(){return 1;} void main(void){f(1);}", "expected"},
	} {
		if _, err := Parse([]byte(tc.src)); err == nil || !strings.Contains(err.Error(), tc.why) {
			t.Errorf("%s: %v", tc.src, err)
		}
	}
}

func TestNestedExternBound(t *testing.T) {
	mustParseIR(t, `
 void main(void) {
    extern char a[10];
    extern int matrix[3][4];
    {
       extern char a[];
       extern int matrix[][4];
       _Static_assert(sizeof a == 10, "array bound");
       _Static_assert(sizeof matrix == 24, "outer dimension");
    }
 }
 char a[10];
 int matrix[3][4];`)
	for _, src := range []string{
		`{extern char a[10];} {extern char a[]; int x=sizeof a;}`,
		`extern char a[]; {extern char a[10];} int x=sizeof a;`,
	} {
		if err := CheckUnit(Unit{Source: []byte("void main(void){" + src + "}")}); err == nil || !strings.Contains(err.Error(), "incomplete") {
			t.Errorf("%s: %v", src, err)
		}
	}
}
