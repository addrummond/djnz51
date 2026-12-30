package ir

import (
	"strings"
	"testing"
)

func TestRequireOperandAndLocation(t *testing.T) {
	p, err := ParseUnits([]Unit{{Name: "main.c", Source: []byte(`int value(void) { return 4; }
void main(void) {
#line 20 "plan.h"
	__djnz51_consteval_assert(value());
}
`)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range p.Funcs {
		if f.Name != "main" {
			continue
		}
		if len(f.Code) != 3 {
			t.Fatalf("unexpected instructions: %+v", f.Code)
		}
		call, marker := f.Code[0], f.Code[1]
		if call.Op != OpCall || call.Name != "value" || marker.Op != OpRequire ||
			marker.X != call.Dst || marker.Dst != -1 || marker.Line != 20 || marker.Origin != "plan.h" {
			t.Fatalf("unexpected call and requirement: %+v %+v", call, marker)
		}
		return
	}
	t.Fatal("missing main")
}

func TestRequireUsesFoldedOperand(t *testing.T) {
	p := mustParseIR(t, "void main(void) { __djnz51_consteval_assert(2 + 3); }")
	folded, _ := p.FoldConstants()
	code := folded.Funcs[0].Code
	if len(code) != 3 || code[0].Op != OpConst || code[0].Value != 5 ||
		code[1].Op != OpRequire || code[1].X != code[0].Dst {
		t.Fatalf("unexpected folded instructions: %+v", code)
	}
	if err := folded.Verify(); err != nil {
		t.Fatal(err)
	}
}

func TestRequireDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"void f(void) {} void main(void) { __djnz51_consteval_assert(f()); }", "expects a scalar expression"},
		{"void main(void) { __djnz51_consteval_assert(1, 2); }", "expected string literal"},
		{`void main(void) { __djnz51_consteval_assert(1, "a", "b"); }`, `expected ")"`},
		{"void main(void) { __djnz51_require(1); }", "use __djnz51_consteval_assert"},
		{"int main(void) { return __djnz51_consteval_assert(1); }", "not a declared function"},
	} {
		if _, err := Parse([]byte(tc.src)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Parse(%q) = %v, want %q", tc.src, err, tc.want)
		}
	}
}

func TestConstevalAssertMessages(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`check(3);`, ""},
		{`check(9);`, "main.c:9: in call to check: pins.h:3: compile-time assertion failed: Invalid GPIO pin"},
		{`check(input);`, "cannot establish compile-time assertion: Invalid GPIO pin"},
		{`__djnz51_consteval_assert(input, "unknown");`, "cannot establish compile-time assertion: unknown"},
		{`__djnz51_consteval_assert(1, "ok"); __djnz51_consteval_assert(0, "100% wrong");`, "compile-time assertion failed: 100% wrong"},
		{`if (0) __djnz51_consteval_assert(0, "dead");`, ""},
	} {
		p, err := ParseUnits([]Unit{{Name: "main.c", Source: []byte(`volatile unsigned input;
#line 2 "pins.h"
static void check(unsigned pin) {
    __djnz51_consteval_assert(pin < 8, "Invalid " "GPIO pin");
}
#line 9 "main.c"
void main(void) { ` + tc.body + ` }`)}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = p.Evaluate()
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: got %v, want %q", tc.body, err, tc.want)
		}
	}
}
