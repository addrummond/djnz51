package parse

import (
	"strings"
	"testing"
)

func TestLineSplicing(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		src := strings.Join([]string{`in\`, `t va\`, `lue=1\`, `2; /\`, `/ comment \`, `not C`, `char *s="a\`, `b";`, `int last;`}, nl)
		u := unit(t, src)
		if len(u.Declarations) != 3 {
			t.Fatal(len(u.Declarations))
		}
		a := u.Declarations[0].Declarators[0]
		if a.Name.Text != "value" || a.Init.Expr.At.Text != "12" {
			t.Fatal(a)
		}
		if b := u.Declarations[1].Declarators[0].Init.Expr.At; b.Text != `"ab"` || b.Line != 7 {
			t.Fatal(b)
		}
		if c := u.Declarations[2].At; c.Line != 9 {
			t.Fatal(c)
		}
	}
}

func TestDirectiveAtParserBoundary(t *testing.T) {
	_, err := Parse("#define X 1\nint value = X;", "input.c")
	if err == nil || !strings.Contains(err.Error(), "expected preprocessed input") {
		t.Fatal(err)
	}
	u := unit(t, "#line 41 \"header.h\"\nint va\\\nlue;\nint next;")
	if at := u.Declarations[1].At; at.File != "header.h" || at.Line != 43 {
		t.Fatal(at)
	}
}

func TestReject24BitLiteralSuffixes(t *testing.T) {
	for _, literal := range []string{
		"8388607i24", "0xffffffui24", "0b1i24", "077ui24",
		"1.0f24", "1e2F24", "0x1p-3f24", "0x1.8p0F24",
	} {
		_, err := Parse("int x = "+literal+";", "input.c")
		if err == nil || !strings.Contains(err.Error(), "invalid numeric literal") {
			t.Errorf("%s: expected invalid numeric literal, got %v", literal, err)
		}
	}
}

func TestIncludeIdentity(t *testing.T) {
	u := unit(t, `#line 1 "one.h" 1
#line 8 "shown.c"
[[djnz51::private]] int foo(void);
#line 1 "two.h" 1
typedef int foo;
#line 9 "shown.c" 2
int call(void) {return foo();}
#line 2 "test.c" 2
foo value;`)
	if len(u.Declarations) != 4 {
		t.Fatal(len(u.Declarations))
	}
	for i, want := range []string{"one.h", "two.h", "one.h", "test.c"} {
		if got := u.Declarations[i].At.Source; got != want {
			t.Fatalf("%d: got %q want %q", i, got, want)
		}
	}
	if u.Declarations[0].At.File != "shown.c" || u.Declarations[0].Attributes[0].Name.Text != "private" {
		t.Fatal(u.Declarations[0])
	}
}

func TestDigitSeparators(t *testing.T) {
	for input, want := range map[string]string{
		"1'000": "1000", "1'000'000L": "1000000L", "0xAB'CDu": "0xABCDu", "0b10'01": "0b1001", "1.2'5e1'0": "1.25e10", "0x1.a'fp-1'0": "0x1.afp-10",
	} {
		u := unit(t, "int x="+input+";")
		if got := u.Declarations[0].Declarators[0].Init.Expr.At.Text; got != want {
			t.Errorf("%s: got %q, want %q", input, got, want)
		}
	}
	for _, input := range []string{"1''2", "1'", "0x'1", "1'e3", "1e'2", "1.'0", "0x1p1'a", "1'u"} {
		if _, err := Parse("int x="+input+";", "input.c"); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
}
