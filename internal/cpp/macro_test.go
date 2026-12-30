package cpp

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestMacroStringification(t *testing.T) {
	path := filepath.Join(t.TempDir(), "strings.c")
	writeFile(t, path, `#define RAW(x) # x
#define EXPAND(x) RAW(x)
#define PORT 2
#define MIX(x) #x, P##x, x, "#x"
#define TWO(x,y) x + y
RAW(PORT) EXPAND(PORT)
RAW(  a  /* gap */ b
       + "two  words" + '\n'  )
RAW("a\"b\\c") RAW()
RAW(TWO(1))
MIX(PORT)
`)
	got := strings.TrimSpace(process(t, path, nil, nil))
	want := `"PORT" "2"
"a b + \"two  words\" + '\\n'"

"\"a\\\"b\\\\c\"" ""
"TWO(1)"
"PORT", PPORT, 2, "#x"`
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestEncodingPrefixTokensAreNotMacroExpanded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefixes.c")
	writeFile(t, path, `#define L changed
#define u changed
#define U changed
#define u8 changed
#define STR(x) #x
#define CAT(a,b) a##b
L"x" u"x" U"x" u8"x" L'c' u'c' U'c'
STR(L"x") STR(u"x") STR(U"x") STR(u8"x") STR(L'c') STR(u'c') STR(U'c')
CAT(L,"x") CAT(u,'c') CAT(U,"y") CAT(u8,"z")
`)
	got := strings.TrimSpace(process(t, path, nil, nil))
	want := `L"x" u"x" U"x" u8"x" L'c' u'c' U'c'
"L\"x\"" "u\"x\"" "U\"x\"" "u8\"x\"" "L'c'" "u'c'" "U'c'"
L"x" u'c' U"y" u8"z"`
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestUnterminatedPrefixedLiteral(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unterminated.c")
	for _, src := range []string{`L"missing`, `u'missing`, `U"missing\\`, `u8"missing`} {
		writeFile(t, path, src)
		if _, err := Process(path, nil, nil); err == nil || !strings.Contains(err.Error(), "unterminated string or character literal") {
			t.Errorf("%q: got error %v", src, err)
		}
	}
}

func TestVariadicMacros(t *testing.T) {
	path := filepath.Join(t.TempDir(), "args.c")
	writeFile(t, path, `#define N 17
#define PAIR(a,b) a+b
#define FORWARD(fn,...) fn(__VA_ARGS__)
#define SHOW(...) #__VA_ARGS__
#define BOTH(x,...) #x, #__VA_ARGS__, x(__VA_ARGS__)
#define ADD_SUFFIX(x,...) x##__VA_ARGS__
#define WRAP(...) pre##__VA_ARGS__##post
FORWARD(PAIR,N,(N+1))
SHOW(N,N ,  N) SHOW()
BOTH(print, "a,b", (N, N), PAIR(1,2))
BOTH(fn,)
ADD_SUFFIX(12,U) ADD_SUFFIX(12,)
WRAP(first, N, last) WRAP()
`)
	got := strings.TrimSpace(process(t, path, nil, nil))
	want := `17+(17+1)
"N,N , N" ""
"print", "\"a,b\", (N, N), PAIR(1,2)", print("a,b", (17, 17), 1+2)
"fn", "", fn()
12U 12
prefirst, 17, lastpost prepost`
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestInvalidMacroOperators(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.c")
	for _, src := range []string{
		"#define F(x) #",
		"#define F(x) #other",
		"#define F(x) # (x)",
		"#define F(...,x) x",
		"#define F(x...) x",
		"#define F(x) __VA_ARGS__",
		"#define F(x) x##__VA_ARGS__",
		"#define F(__VA_ARGS__) 0",
		"#define F(x,...) x\nF(1)",
	} {
		writeFile(t, path, src)
		if _, err := Process(path, nil, nil); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
}
