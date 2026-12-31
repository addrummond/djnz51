package ir

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
)

func TestVariadicAccessDiagnostics(t *testing.T) {
	const prefix = `#include <stdio.h>
#include <stdarg.h>
[[djnz51::putchar]] int emit(int c) { return c; }
volatile int n;
void take(int tag, ...) {
    va_list a, b;
    va_start(a, tag);
    va_copy(b, a);
    va_arg(b, long);
    va_end(b);
    va_end(a);
}
void main(void) {
`
	for _, tc := range []struct{ call, want string }{
		{`printf("%ld", n)`, "variadic argument 1 has type int, but va_arg reads long"},
		{`printf("%s", 42u)`, "unsigned, but va_arg reads char *"},
		{`printf("%d", "bad")`, "char *, but va_arg reads int"},
		{`printf("%f", 42)`, "int, but va_arg reads double"},
		{`printf("%d", 1.0)`, "double, but va_arg reads int"},
		{`printf("value=%d", 42L)`, "long, but va_arg reads int"},
		{`printf("%d %d", n, 1L)`, "variadic argument 2 has type long"},
		{`printf("%d %d", n)`, "missing variadic argument 2"},
		{`printf("%s", (int *)0)`, "int *, but va_arg reads char *"},
		{`printf("%d %s", n, n)`, "variadic argument 2 has type int"},
		{`printf("%% %08ld", n)`, "int, but va_arg reads long"},
		{`printf("%s")`, "missing variadic argument 1"},
		{`take(0, n)`, "int, but va_arg reads long"},
		{`take(0, 1L)`, ""},
		{`printf("%d", n); printf("%ld", n)`, "int, but va_arg reads long"},
		{`printf("%d", n, 3L)`, ""},
		{`printf("%% %d %s %f", (char)n, "ok", (float)n)`, ""},
		{`printf(n ? "%ld" : "%d", n)`, ""},
	} {
		t.Run(tc.call, func(t *testing.T) {
			src, err := cpp.ProcessSource("calls.c", []byte(prefix+tc.call+";\n}"), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			prog, err := Parse(src)
			if err != nil {
				t.Fatal(err)
			}
			checkAccessWarning(t, prog, tc.want, "calls.c:14:")
		})
	}
}

func TestCastAccessDiagnostics(t *testing.T) {
	const prefix = `int g;
long read(void *p) { return *(long *)p; }
volatile long out;
void main(void) { int x=1;
`
	for _, tc := range []struct {
		body string
		bad  bool
	}{
		{"out = *(long *)&x;", true},
		{"out = read(&x);", true},
		{"out = *(long *)&g;", true},
		{"void *p = &x; out = *(long *)p;", true},
		{"*(long *)&x = 1;", true},
		{"long *p = (long *)&x;", false},
		{"long *p = (long *)&x; out = *(int *)p;", false},
		{"out = sizeof(*(long *)&x);", false},
		{"if (0) out = *(long *)&x;", false},
		{"long y=1; long *p=(long *)&x; p=&y; out=*p;", false},
		{"out = *(unsigned char *)&x;", false},
		{"out = *(unsigned *)&x;", false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			prog := mustParseIR(t, prefix+tc.body+"}")
			want := ""
			if tc.bad {
				want = "access to int object through incompatible long lvalue"
			}
			checkAccessWarning(t, prog, want, "")
		})
	}
}

func TestSameWidthAccess(t *testing.T) {
	prog := mustParseIR(t, "volatile float out; void main(void){long n=1;out=*(float *)&n;}")
	checkAccessWarning(t, prog, "access to long object through incompatible float lvalue", "")
}

func checkAccessWarning(t *testing.T, prog *Program, want, location string) {
	t.Helper()
	w := prog.Warnings
	if want == "" {
		if len(w) != 0 {
			t.Fatalf("unexpected warnings: %v", w)
		}
		return
	}
	if len(w) != 1 || !strings.Contains(w[0], location) || !strings.Contains(w[0], ": warning: ") || !strings.Contains(w[0], want) {
		t.Fatalf("want warning %q at %q, got %v", want, location, w)
	}
}

func TestAccessWarningsAcrossCalls(t *testing.T) {
	prog := mustParseIR(t, `volatile long out;
long read(void *p) {return *(long *)p;}
void main(void){
	int x=1;
	out=read(&x);
	out=read(&x);
	*(long *)&x=2;
}`)
	if len(prog.Warnings) != 2 || !strings.HasPrefix(prog.Warnings[0], "2:") || !strings.HasPrefix(prog.Warnings[1], "7:") {
		t.Fatalf("want one warning per access site, got %v", prog.Warnings)
	}
}

func TestAccessLoopState(t *testing.T) {
	prog := mustParseIR(t, `volatile long out;
void main(void) {
    int x=1;
    long y=2;
    void *p=&y;
    for (;;) {
        out=*(long *)p;
        p=&x;
    }
}`)
	checkAccessWarning(t, prog, "access to int object through incompatible long lvalue", "7:")
	// Revisit the same loop with a small budget. The repeated state
	// should leave room for other functions in the program.
	c := accessChecker{evaluator: newEvaluator(prog)}
	c.steps = 1000
	c.walk("main", nil, nil, 0)
	if c.steps <= 0 {
		t.Fatal("repeated loop state exhausted the evaluation budget")
	}
}
