package cpp

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestRescanStream(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stream.c")
	writeFile(t, path, `#define CALL(x) x+1
#define NAME CALL
#define START CALL(
#define LINE __LINE__
#define PAIR(a,b) a,b
#define E 1e
#define D() .
#define X 7
NAME
/* gap */
(41)
START 41)
E+2 D()5 .1X
#line 80 "test.c"
PAIR(
LINE,
__LINE__) __LINE__
`)
	got := strings.Join(strings.Fields(process(t, path, nil, nil)), " ")
	if got != "41+1 41+1 1e +2 . 5 .1X #line 80 \"test.c\" 81,82 82" {
		t.Fatal(got)
	}
}

func TestMacroDefinitionConstraints(t *testing.T) {
	path := filepath.Join(t.TempDir(), "defs.c")
	for _, src := range []string{
		"#define X+42", "#define X 1\n#define X 2", "#define X 1+2\n#define X 1 +2",
		"#define F(x) x\n#define F(y) y", "#define F() 1\n#define F 1",
		"#define defined 1", "#undef __STDC__", "#define __LINE__ 1", "#undef __FILE__",
		"#define F() __VA_OPT__(bad)", "#define F(...) __VA_OPT__(__VA_OPT__(x))",
		"#define F(...) __VA_OPT__(x##)", "#define F(...) __VA_OPT__",
		"#if (1,2)\n#endif", "#if __has_include(bad)\n#endif",
	} {
		writeFile(t, path, src)
		if _, err := Process(path, nil, nil); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
	writeFile(t, path, "#define F(x) x + 1\n#define F(x) x/**/+  1\n#if 1 || (1,0)\nF(3)\n#endif")
	if got := strings.Fields(process(t, path, nil, nil)); strings.Join(got, " ") != "3 + 1" {
		t.Fatal(got)
	}
}

func TestVAOpt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tail.c")
	writeFile(t, path, `#define EMPTY
#define F(x,...) f(x __VA_OPT__(,) __VA_ARGS__)
#define G(...) a##__VA_OPT__(b)##c
#define S(...) #__VA_OPT__(x(__VA_ARGS__))
#define N 42
F(0)
F(0,EMPTY)
F(0,N,(3,4))
G() G(1)
S() S(N)
`)
	got := strings.Join(strings.Fields(process(t, path, nil, nil)), " ")
	if got != `f(0) f(0) f(0 , 42,(3,4)) ac abc "" "x(42)"` {
		t.Fatal(got)
	}
}

func TestHasInclude(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.c")
	writeFile(t, path, `#define stdint other
#define LOCAL "local.h"
#define CHECK(x) __has_include(x)
#line 50 "other.c"
#if defined(__has_include) && __has_include(<stdint.h>) && CHECK(LOCAL) && !__has_include(<local.h>) && !__has_include("absent.h")
#include LOCAL
#else
#error unexpected include search
#endif
`)
	data, err := ProcessOverlay(path, nil, nil, map[string][]byte{filepath.Join(dir, "local.h"): []byte("present")})
	if err != nil || !bytes.Contains(data, []byte("present")) {
		t.Fatalf("%s %v", data, err)
	}
}

func TestWarning(t *testing.T) {
	var warnings, out strings.Builder
	p := processor{macros: map[string]*macro{}, warnings: &warnings}
	err := p.processFile("test.c", []byte("#if 0\n#warning hidden\n#endif\n#line 30 \"virtual.c\"\n#warning hello\nOK"), nil, &out)
	if err != nil || warnings.String() != "virtual.c:30: warning: hello\n" || !strings.Contains(out.String(), "OK") {
		t.Fatalf("%q %q %v", warnings.String(), out.String(), err)
	}
}

func TestHideSetAcrossSubstitution(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rescan.c")
	writeFile(t, path, `#define A(a) a
#define B A
#define F(x) x x
#define G F
A(B)(2) A(A(3))
F(G)(2)
`)
	got := strings.TrimSpace(process(t, path, nil, nil))
	if got != "A(2) 3\nF F(2)" {
		t.Fatal(got)
	}
}

func TestStreamLocations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "locations.c")
	for _, src := range []string{"F(1,2)", "F(", "\"unterminated", "_Pragma(42)"} {
		writeFile(t, path, "#define F(x) x\n#line 50 \"virtual.c\"\nF(1)\n"+src)
		if _, err := Process(path, nil, nil); err == nil || !strings.Contains(err.Error(), "virtual.c:51:") {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestExpansionBlocks(t *testing.T) {
	p := processor{macros: map[string]*macro{}, sources: new(Sources)}
	for _, s := range []string{"PAIR(a,b) a,b", "TWICE(x) PAIR(x,x)", "SIX 6", "NINE 9"} {
		if err := p.define(s); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 100; i++ {
		p.line = i
		got, err := p.expandAt("PAIR(TWICE(SIX),TWICE(NINE))\n", nil, "x.c")
		if err != nil || got != "6,6,9,9\n" {
			t.Fatalf("block %d: %q, %v", i, got, err)
		}
		if _, err := p.expand(""); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 100; i++ {
		if p.sources.ConstantName("x.c", i, 6) != "SIX" || p.sources.ConstantName("x.c", i, 9) != "NINE" {
			t.Fatalf("lost constant name on line %d", i)
		}
	}
}

func BenchmarkExpandBlocks(b *testing.B) {
	p := processor{macros: map[string]*macro{}}
	if err := p.define("DOUBLE(x) ((x)+(x))"); err != nil {
		b.Fatal(err)
	}
	text := strings.Repeat("int x = DOUBLE(5);\n", 64)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.expand(text); err != nil {
			b.Fatal(err)
		}
	}
}
