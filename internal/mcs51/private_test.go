package mcs51

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func privateFiles(t *testing.T, files map[string]string, units ...string) ([]string, error) {
	t.Helper()
	root := t.TempDir()
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	paths := make([]string, len(units))
	for i, u := range units {
		paths[i] = filepath.Join(root, u)
	}
	_, err := ParseFiles(paths, nil, nil)
	return paths, err
}

func TestPrivateSourceScope(t *testing.T) {
	paths, err := privateFiles(t, map[string]string{
		"main.c": `typedef unsigned char local_type;
[[djnz51::private]] int helper(void){return 1;}
#include "outer.inc"
#include "inner.c"
#include "again.h"
#include "again.h"
local_type result;
void main(void){result=helper()+outer()+inner()+shadow(8)+again();}`,
		"again.h": `#ifndef AGAIN
#define AGAIN
[[djnz51::private]] int helper(void){return 32;}
#else
int again(void){int (*p)(void)=helper;return p();}
#endif`,
		"outer.inc": `[[djnz51::private]] static int helper(void);
[[djnz51::private]] int local_type(void){return 16;}
#include "inner.c"
#line 34 "different.c"
[[djnz51::private]] int helper(void){return 2;}
inline int outer(void){return helper()+local_type();}
int shadow(int helper){return helper;}`,
		"inner.c": `#ifndef INNER
#define INNER
#line 34 "different.c"
[[djnz51::private]] int helper(void){return 4;}
int inner(void){return helper();}
#endif`,
	}, "main.c")
	if err != nil {
		t.Fatal(err)
	}
	out, err := CompileFiles(paths, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	m := imageMachine{t: t, out: out}
	for a, b := range out.Image {
		m.cpu.Code[a] = b
	}
	m.start()
	m.until("@halt")
	if n := m.read("result"); n != 63 {
		t.Fatalf("got %d, want 63", n)
	}
}

func TestPrivateVisibility(t *testing.T) {
	const decl = "[[djnz51::private]] int secret(void){return 42;}\n"
	for _, tc := range []struct{ name, main, header string }{
		{"includer", "#include \"api.h\"\nvoid main(void){secret();}", decl},
		{"included", decl + "#include \"api.h\"\nvoid main(void){}", "int api(void){return secret();}"},
		{"macro", "#include \"api.h\"\nvoid main(void){CALL();}", decl + "#define CALL() secret()\n"},
		{"line", "#include \"api.h\"\n#line 2 \"api.h\"\nvoid main(void){secret();}", "#line 1 \"api.h\"\n" + decl},
		{"order", "void main(void){secret();}\n" + decl, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := privateFiles(t, map[string]string{"main.c": tc.main, "api.h": tc.header}, "main.c")
			if err == nil || !strings.Contains(err.Error(), `"secret" is not a declared function`) {
				t.Fatal(err)
			}
		})
	}
}

func TestPrivateSharedWrapper(t *testing.T) {
	files := map[string]string{
		"api.h": `[[djnz51::private]] int helper(void){return VALUE;}
[[djnz51::private]] int nested(void){return helper();}
inline int api(void){return nested();}`,
		"a.c": "#define VALUE 3\n#include \"api.h\"\nint helper(void){return 4;} void main(void){api();helper();}",
		"b.c": "#define VALUE 3\n#include \"api.h\"\n",
	}
	if _, err := privateFiles(t, files, "a.c", "b.c"); err != nil {
		t.Fatal(err)
	}
	files["a.c"] = "static int state;\n" + files["a.c"]
	for _, v := range []string{"4", "state"} {
		if v == "state" {
			files["a.c"] = strings.Replace(files["a.c"], "#define VALUE 3", "#define VALUE state", 1)
		}
		files["b.c"] = "static int state;\n#define VALUE " + v + "\n#include \"api.h\"\n"
		if _, err := privateFiles(t, files, "a.c", "b.c"); err == nil || !strings.Contains(err.Error(), "inconsistent inline definition") {
			t.Fatal(err)
		}
	}
}

func TestBundledPrivate(t *testing.T) {
	for _, tc := range []struct{ file, call string }{
		{"stdio.h", "__decimal_printf(\"x\")"}, {"stdio.h", "__buffer_format()"}, {"math.h", "__trig(0,1)"},
	} {
		_, err := privateFiles(t, map[string]string{"main.c": "#include <" + tc.file + ">\nvoid main(void){" + tc.call + ";}"}, "main.c")
		if err == nil || !strings.Contains(err.Error(), "not a declared function") {
			t.Fatal(tc, err)
		}
	}
}

func TestPrivateStdioCallbacks(t *testing.T) {
	paths, err := privateFiles(t, map[string]string{
		"main.c": `#include <stdio.h>
int same(int (*fn)(const char *, ...));
int report(int (*fn)(const char *, ...)) { return fn("answer=%d", 42); }
int bounded(int (*fn)(char *, size_t, const char *, ...), char *p) {
    return fn(p, 16, "limit=%d", 8);
}
char buf[16];
unsigned char result, used, last;
[[djnz51::putchar]] int emit(int c) { ++used; last = c; return c; }
void main(void) {
    result = same(printf) && report(printf) == 9 && used == 9 && last == '2'
          && bounded(&snprintf, buf) == 7 && buf[6] == '8' && !buf[7];
}`,
		"other.c": `#include <stdio.h>
int same(int (*fn)(const char *, ...)) { return fn == &printf; }`,
	}, "main.c", "other.c")
	if err != nil {
		t.Fatal(err)
	}
	out, err := CompileFiles(paths, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	m := imageMachine{t: t, out: out}
	for a, b := range out.Image {
		m.cpu.Code[a] = b
	}
	m.start()
	m.until("@halt")
	if n := m.read("result"); n != 1 {
		t.Fatalf("callback checks returned %d, want 1", n)
	}
}
