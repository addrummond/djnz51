package cpp

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestMacroOperatorBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operators.c")
	writeFile(t, path, `#define OP(x) x
a OP(&)=b;
a OP(|)=b;
a OP(^)=b;
a OP(<<)=b;
a OP(>>)=b;
a <OP(<=)b;
a OP(>>=)b;
a OP(&)&b;
a OP(|)|b;
`)
	got := process(t, path, nil, nil)
	for _, part := range []string{"& =", "| =", "^ =", "<< =", ">> =", "< <=", ">>=", "& &", "| |"} {
		if !strings.Contains(got, part) {
			t.Errorf("missing %q in %s", part, got)
		}
	}
}

func TestTokenPaste(t *testing.T) {
	path := filepath.Join(t.TempDir(), "paste.c")
	writeFile(t, path, `#define PORT 0
#define GET_(n) P ## n ## MDIN
#define GET(n) GET_(n)
#define P0MDIN 42
#define CONCAT_(x,y) x##y
#define CONCAT(x,y) CONCAT_(x,y)
#define DELAY() goto CONCAT(exit_,__LINE__); CONCAT(exit_,__LINE__):
#define BOTH(n) n, P##n, n##U
#define DONE(_) done()
#define HASH "##"
GET(PORT) GET_(PORT)
DELAY()
BOTH(PORT) BOTH(1)
DONE() HASH
`)
	got := strings.TrimSpace(process(t, path, nil, nil))
	want := `42 PPORTMDIN
goto exit_12; exit_12:
0, PPORT, PORTU 1, P1, 1U
done() "##"`
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestBadPaste(t *testing.T) {
	path := filepath.Join(t.TempDir(), "paste.c")
	for _, src := range []string{"#define A(x) ##x", "#define A(x) x##", "#define A(x) x##+\nA(z)", "#define A(x) x##n\nA(+)"} {
		writeFile(t, path, src)
		if _, err := Process(path, nil, nil); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
}

func TestPreprocessingTokens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.c")
	writeFile(t, path, `#define JOIN(a,b) a ## b
#define EQ(x) x ## =
#define LSHIFT < ## <
#define u8 broken
JOIN(+,=) JOIN(>,>=) EQ(!) LSHIFT JOIN(.,5)
JOIN(u8,"word") u8"hello"
int a[1] = { 1 | 2 \
};
`)
	got := process(t, path, nil, nil)
	for _, part := range []string{"+= >>= != << .5", `u8"word" u8"hello"`, "int a[1] = { 1 | 2", "};"} {
		if !strings.Contains(got, part) {
			t.Errorf("missing %q in %q", part, got)
		}
	}
}

func TestTrigraphsAreLiteral(t *testing.T) {
	path := filepath.Join(t.TempDir(), "literal.c")
	const text = `"??= ??/ ??' ??( ??) ??! ??< ??> ??-"`
	writeFile(t, path, "const char s[] = "+text+";\n// ??/\nint visible;\n")
	got := process(t, path, nil, nil)
	if !strings.Contains(got, text) || !strings.Contains(got, "int visible;") {
		t.Fatalf("unexpected replacement or line splice: %q", got)
	}
}

func TestSplicedTokenLocations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "splice.c")
	writeFile(t, path, `#define L() __LINE__
#define ID(x) x
#define S(x) #x
#line 12
__LINE__ \
__LINE__ \
L()
ID(\
__LINE__)
S(a+\
b)
__LI\
NE__ __LINE__
\u00e9 \
__LINE__
`)
	got := process(t, path, nil, nil)
	if !strings.Contains(strings.Join(strings.Fields(got), " "), `12 13 14 16 "a+b" 19 20 é 22`) {
		t.Fatal(got)
	}
}

func TestDigitSeparators(t *testing.T) {
	path := filepath.Join(t.TempDir(), "digits.c")
	writeFile(t, path, `#define STR(x) #x
#define UL(x) x##UL
#define N 1'000
#if N != 1000 || UL(0xff'ff) != 65535
#error bad value
#endif
STR(1'000) UL(1'000) // ignored
int x=1'000 /* ignored */ + \u03B1;
int y=1'000/'2'; const char *s="1'000//";
`)
	got := process(t, path, nil, nil)
	for _, part := range []string{`"1'000" 1'000UL`, `int x=1'000`, "+ α;", `int y=1'000/'2';`, `"1'000//"`} {
		if !strings.Contains(got, part) || strings.Contains(got, "ignored") {
			t.Errorf("missing %s or retained comment in %s", part, got)
		}
	}
}
