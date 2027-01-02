package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type fixture struct {
	t    *testing.T
	c    compiler
	root string
	docs snapshot
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	return &fixture{t: t, c: compiler{roots: []string{root}}, root: root, docs: snapshot{}}
}
func (f *fixture) set(name, text string) string {
	path := filepath.Join(f.root, name)
	f.docs[path] = buffer(path, text)
	return fileURI(path)
}
func (f *fixture) ask(method, marked string) any {
	f.t.Helper()
	before, after, ok := strings.Cut(marked, "§")
	if !ok {
		f.t.Fatal("missing cursor")
	}
	uri := f.set("main.c", before+after)
	pos, e := location(before, len(before))
	if e != nil {
		f.t.Fatal(e)
	}
	params, _ := json.Marshal(object{"textDocument": object{"uri": uri}, "position": pos})
	got, e := f.c.query(f.t.Context(), f.docs, "textDocument/"+method, params)
	if e != nil {
		f.t.Fatal(e)
	}
	return got
}
func (f *fixture) items(marked string, want, unwanted []string) {
	f.t.Helper()
	result := f.ask("completion", marked)
	var labels []string
	if result != nil {
		for _, item := range result.([]object) {
			labels = append(labels, item["label"].(string))
		}
	}
	for _, expected := range want {
		if !slices.Contains(labels, expected) {
			f.t.Errorf("%q missing from %d items for %q", expected, len(labels), marked)
		}
	}
	for _, bad := range unwanted {
		if slices.Contains(labels, bad) {
			f.t.Errorf("unexpected %q for %q", bad, marked)
		}
	}
}
func (f *fixture) hover(marked, substring string) {
	f.t.Helper()
	h := f.ask("hover", marked)
	if h == nil || !strings.Contains(h.(object)["contents"].(object)["value"].(string), substring) {
		f.t.Errorf("want hover %q on %q, got %v", substring, marked, h)
	}
}
func (f *fixture) definition(marked, uri string, want position) {
	f.t.Helper()
	got := f.ask("definition", marked)
	if got == nil || got.(object)["uri"] != uri || got.(object)["range"].(span).Start != want {
		f.t.Errorf("want %s %v for %q, got %v", uri, want, marked, got)
	}
}
func TestPartialExpressions(t *testing.T) {
	f := newFixture(t)
	fields := []string{"alpha", "beta"}
	prefix := "typedef struct Point { int alpha; unsigned char beta; } Point;\n"
	for _, expr := range []string{
		"void f(void){Point point;point.§",
		"void f(void){Point point;point.§;}",
		"void f(Point *p){p->§",
		"void f(Point *p){p->§;}",
		"void f(void){Point a[2];a[1].§",
		"Point get(void); void f(void){get().§",
	} {
		f.items(prefix+expr, fields, []string{"Point", "p", "int"})
	}
	f.items(prefix+"void f(void){Point point;point.al§", []string{"alpha"}, []string{"beta"})
	f.items(prefix+"void f(unsigned value){int count;co§", []string{"count"}, []string{"value"})
	f.items(prefix+"void f(unsigned value){int count; §", []string{"count", "Point", "value"}, nil)
	f.items("struct Item{int x;}; struct I§", []string{"Item"}, []string{"int", "x"})
	f.items("[[djnz51::s§", []string{"sbit", "sfr"}, []string{"struct", "static"})
	f.set("my header.h", "")
	f.items("#include \"my h§", []string{"my header.h"}, nil)
	f.items("#include <std§", []string{"stdio.h", "stdint.h"}, []string{"my header.h"})
}
func TestScopeAndTypes(t *testing.T) {
	f := newFixture(t)
	uri := fileURI(filepath.Join(f.root, "main.c"))
	src := "int n;\nint f(int n){\n  { unsigned char n; n=1; }\n  return n;\n}\n"
	f.definition(strings.Replace(src, "n=1", "§n=1", 1), uri, position{2, 18})
	f.definition(strings.Replace(src, "return n", "return §n", 1), uri, position{1, 10})
	f.hover(strings.Replace(src, "n=1", "§n=1", 1), "8-bit")
	f.hover(strings.Replace(src, "return n", "return §n", 1), "16-bit")
	f.items("int x;void f(void){int a;{int b;} §;int c;}int y;", []string{"x", "a", "f"}, []string{"b", "c", "y"})
	f.items("void f(void){for(int i=0;i<10;i++){int j;} §;}", nil, []string{"i", "j"})
	f.items("void f(void){for(int i=0;i<10;i++){ §; }}", []string{"i"}, nil)
	f.items("int f(int parameter); void g(void){ §;}", nil, []string{"parameter"})
	f.hover("#include <stdint.h>\n§uint16_t value;", "16-bit")
	f.hover("enum Color { Red=7 };int x=§Red;", "= 7")
	f.hover("constexpr int answer = 42; int f(void){return §answer;}", "= 42")
	for _, p := range []string{"efm8bb3", "efm8sb1"} {
		f.set(configName, "target='"+p+"'")
		width := "24-bit"
		if p == "efm8sb1" {
			width = "16-bit"
		}
		f.hover("int *ptr; void f(void){ §ptr=0; }", width)
	}
	f.definition("struct S{long value;}; int f(struct S *p){return p->§value;}", uri, position{0, 14})
	f.hover("struct S{long value;}; int f(struct S *p){return p->§value;}", "32-bit")
}
func TestMacroVisibilityAndOrigins(t *testing.T) {
	f := newFixture(t)
	uri := fileURI(filepath.Join(f.root, "main.c"))
	prefix := "#define ALIAS 8\n#define ID(x) (x)\nint n;\n"
	f.definition(prefix+"int f(void){return ID(§n)+n;}", uri, position{2, 4})
	f.definition(prefix+"int f(void){return §ID(n)+n;}", uri, position{1, 8})
	f.hover(prefix+"int f(void){return §ALIAS;}", "#define ALIAS 8")
	f.items(prefix+"#undef ALIAS\nvoid f(void){ §; }\n#define LATER 1", []string{"ID"}, []string{"ALIAS", "LATER"})
	f.items("#if 0\n#define DEAD 1\n#endif\nvoid f(void){ §; }", nil, []string{"DEAD"})
	f.definition("#define PAD 1+2+3\n#line 74 \"other.c\"\nint n;\nint f(void){ /*😀*/return PAD + n + §n;}", uri, position{2, 4})
	f.definition("int va\\\nlue;\nint f(void){return §value;}", uri, position{0, 4})
	f.definition("int name;\nint f(void){return na\\\nm§e;}", uri, position{0, 4})
	f.definition("#define A 1\n#undef A\n#define A 2\nint x=§A;", uri, position{2, 8})
}
func TestCrossFileNavigation(t *testing.T) {
	f := newFixture(t)
	f.set(configName, "target='efm8sb1'\nsources=['main.c','lib.c']")
	head := f.set("api.h", "int fn(int a);\n[[djnz51::private]] int secret(void){return 1;}\n")
	lib := f.set("lib.c", "#include \"api.h\"\nint fn(int a){return a;}\nstatic int hidden;\n#define LIB 2\n")
	f.definition("#include \"a§pi.h\"\n", head, position{})
	f.definition("#include \"api.h\"\nint f(void){return §fn(0);}", lib, position{1, 4})
	f.items("#include \"api.h\"\nint f(void){ §; }", []string{"fn"}, []string{"secret", "hidden", "LIB"})
	if got := f.ask("definition", "#include \"api.h\"\nint f(void){return §secret();}"); got != nil {
		t.Fatalf("private declaration leaked: %v", got)
	}
	if got := f.ask("definition", "int f(void){return §fn(0);}"); got != nil {
		t.Fatalf("undeclared name leaked: %v", got)
	}
	f.set("lib.c", "static int fn(int a){return a;}\n")
	f.definition("#include \"api.h\"\nint f(void){return §fn(0);}", head, position{0, 4})
}
func TestDeviceAndLibrary(t *testing.T) {
	f := newFixture(t)
	f.t.Setenv("XDG_CACHE_HOME", t.TempDir())
	for _, part := range []string{"efm8bb3", "efm8sb1"} {
		f.set(configName, "target='"+part+"'")
		prefix := "#include <device.h>\nvoid main(void){"
		f.hover(prefix+"§TMR2CN0=1;}", "SFR 0xC8")
		f.hover(prefix+"§TMR2CN0_TR2=1;}", "mask 0x04")
		f.items(prefix+"TMR2CN0_§", []string{"TMR2CN0_TR2", "TMR2CN0_TF2H"}, nil)
		yes, no := "TMR4CN0", "PMU0CF"
		if part == "efm8sb1" {
			yes, no = no, yes
		}
		f.items(prefix+" §;}", []string{yes}, []string{no})
	}
	got := f.ask("definition", "#include <stdio.h>\nvoid main(void){§printf(\"ok\");}")
	if got == nil {
		t.Fatal("printf missing")
	}
	path, e := pathOf(got.(object)["uri"].(string))
	if e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	pos := got.(object)["range"].(span).Start
	off, e := offset(string(data), pos)
	if e != nil || !strings.HasPrefix(string(data[off:]), "printf(") {
		t.Fatal(pos, e)
	}
}
func TestSignature(t *testing.T) {
	f := newFixture(t)
	prefix := "int outer(int a,int b,int c);\nint inner(int first,int second);\nvoid main(void){"
	for text, expected := range map[string]int{"outer(§": 0, "outer(inner(1,2),§": 1, "outer((1,2),inner(3,4),§": 2, "outer(1,inner(3,§": 1, "outer(1,inner(§": 0} {
		got := f.ask("signatureHelp", prefix+text)
		if got == nil || got.(object)["activeParameter"] != expected {
			t.Error(text, got)
		}
	}
}

func TestOriginalLocations(t *testing.T) {
	f := newFixture(t)
	uri := fileURI(filepath.Join(f.root, "main.c"))
	f.definition("#define def\n#ifdef §def\n#endif\n", uri, position{0, 8})
	f.definition("#define \\\n  ALIAS 1\nint x = §ALIAS;\n", uri, position{1, 2})
	f.definition("_Pragma(\"once\") int n;\nint f(void){return §n;}", uri, position{0, 20})
	f.definition("int \\u03b1, n;\nint f(void){return §n;}", uri, position{0, 12})
	f.definition("int §n;\n#error failure\n", uri, position{0, 4})
}

func TestRepeatedPresumedLocation(t *testing.T) {
	f := newFixture(t)
	uri := f.set("main.c", "#line 42 \"virtual.c\"\n#warning one\n#line 42 \"virtual.c\"\n#warning two\n")
	ds := f.c.check(t.Context(), f.docs)[uri]
	if len(ds) != 2 || ds[0].Range.Start.Line != 1 || ds[1].Range.Start.Line != 3 {
		t.Fatal(ds)
	}
}

func TestCompletionContexts(t *testing.T) {
	f := newFixture(t)
	prefix := "int visible;\n"
	for _, tail := range []string{
		"// vis§", "/* hello\n  vis§ */", "// hello\\\n vis§", "char *s=\"vis§\";", "char *s=\"§",
	} {
		f.items(prefix+tail, nil, []string{"visible", "int", "__DJNZ51__"})
	}
	f.items(prefix+"/* hello */ vis§", []string{"visible"}, nil)
	f.items(prefix+"#define visible 1\n#undef visible\nvoid f(void){vis§", []string{"visible"}, nil)
	f.set("nested/header.h", "")
	f.items("#include \"nes§", []string{"nested/"}, nil)
	f.items("void f(void){ [[djnz51::§", []string{"xdata", "data", "idata", "xdata_at"}, []string{"interrupt", "private"})
	f.hover("[[djnz51::§sfr(0x80)]] volatile unsigned char r;", "SFR")
	f.hover("__float24 thing;void f(void){§thing=0;}", "__float24 thing\n24-bit")
	f.hover("#line 72 \"virtual.c\"\nint x=§__LINE__;", "72")
	if result := f.ask("signatureHelp", "#define F(a,b) ((a)+(b))\nint n=F(1,§"); result == nil || result.(object)["activeParameter"] != 1 {
		t.Fatal(result)
	}
}
func TestNestedMemberRecovery(t *testing.T) {
	f := newFixture(t)
	pre := "struct Inner{long value;}; struct Outer{struct Inner field;};\nvoid f(struct Outer *p){"
	for _, expr := range []string{"(*p).§", "(p)->§", "(p->field).§", "p->field.§"} {
		if strings.Contains(expr, "field") {
			f.items(pre+expr, []string{"value"}, []string{"field"})
		} else {
			f.items(pre+expr, []string{"field"}, []string{"value"})
		}
	}
	f.hover(pre+"return p->field.§value;}", "long value")
}

func TestPixelsNavigation(t *testing.T) {
	root, err := filepath.Abs("../../benchmarks/pixels")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, root: root, c: compiler{roots: []string{root}}, docs: snapshot{}}
	f.set(configName, "target='efm8sb1'\nsources=['main.c','pixels.c']")
	src, err := os.ReadFile(filepath.Join(root, "main.c"))
	if err != nil {
		t.Fatal(err)
	}
	mark := func(name string) string { return strings.Replace(string(src), name, "§"+name, 1) }
	f.definition(mark("shift_right"), fileURI(filepath.Join(root, "pixels.c")), position{18, 8})
	f.definition(mark("PIXEL_SHIFT_MASK"), fileURI(filepath.Join(root, "pixels.h")), position{5, 8})
	f.hover(mark("command;"), "8-bit")
}

func TestHeaderContextByRoot(t *testing.T) {
	f := newFixture(t)
	for _, root := range []string{"a", "b"} {
		f.c.roots = append(f.c.roots, filepath.Join(f.root, root))
	}
	f.set("a/djnz51.toml", "target='efm8bb3'\nsources=['first.c']")
	f.set("a/first.c", "#include \"../b/common.h\"\n")
	f.set("b/djnz51.toml", "target='efm8sb1'\nsources=['second.c']")
	f.set("b/second.c", "#include \"common.h\"\n")
	uri := f.set("b/common.h", "int *ptr;\n")
	params, _ := json.Marshal(object{"textDocument": object{"uri": uri}, "position": position{0, 5}})
	got, err := f.c.query(t.Context(), f.docs, "textDocument/hover", params)
	if err != nil || got == nil || !strings.Contains(got.(object)["contents"].(object)["value"].(string), "16-bit") {
		t.Fatal(got, err)
	}
}

func TestFunctionExtent(t *testing.T) {
	f := newFixture(t)
	list := f.ask("documentSymbol", "int §add(int a) {\n  return a+1;\n}\n").([]object)
	if len(list) < 1 || list[0]["name"] != "add" || list[0]["range"] != (span{position{0, 0}, position{2, 1}}) || list[0]["selectionRange"] != (span{position{0, 4}, position{0, 7}}) {
		t.Fatal(list)
	}
}

func TestInterruptedPreprocessing(t *testing.T) {
	f := newFixture(t)
	uri := fileURI(filepath.Join(f.root, "main.c"))
	const start = "#define SUM(a,b) ((a)+(b))\nint value;\nvoid emit(int a, char *s);\nvoid main(void){"
	for _, call := range []string{`emit(1, "hel`, "SUM(1,", "SUM(1, '"} {
		f.definition(start+"§value=3; "+call, uri, position{1, 4})
		got := f.ask("signatureHelp", start+call+"§")
		if got == nil || got.(object)["activeParameter"] != 1 {
			t.Errorf("second parameter missing in %q: %v", call, got)
		}
		ds := f.c.check(t.Context(), f.docs)[uri]
		if len(ds) != 1 || ds[0].Range.Start.Line != 3 || !strings.Contains(ds[0].Message, "unterminated") {
			t.Errorf("wrong diagnostic for %q: %v", call, ds)
		}
	}
}

func TestMacroArgumentWithConflictingBindings(t *testing.T) {
	f := newFixture(t)
	const source = "int x;\n#define BOTH(n) n=1; {unsigned char n; n=2;}\nvoid main(void){BOTH(§x);}"
	for _, method := range []string{"definition", "hover"} {
		if result := f.ask(method, source); result != nil {
			t.Errorf("%s guessed a binding for a spelling used in two scopes: %v", method, result)
		}
	}
}

func TestNamedUnsavedHeader(t *testing.T) {
	f := newFixture(t)
	const name = "new header.h"
	path := filepath.Join(f.root, name)
	d := buffer(path, "#define BEFORE_SAVE 7\n")
	d.URI = strings.Replace(d.URI, "file://", "untitled:", 1)
	got, err := documentPath(d.URI)
	if err != nil || got != path {
		t.Fatal(got, err)
	}
	f.docs[path] = d
	f.definition("#include \"new header.h\"\nint x=§BEFORE_SAVE;", d.URI, position{0, 8})
	f.definition("#include \"new §header.h\"\n", d.URI, position{})
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unexpected backing file")
	}
	for _, uri := range []string{"untitled:Untitled-1", "untitled://remote/project/x.h", "https://example.org/hello.h"} {
		if _, err := documentPath(uri); err == nil {
			t.Errorf("accepted %q as a local document", uri)
		}
	}
}

func TestMacroArgumentShadowedParameter(t *testing.T) {
	f := newFixture(t)
	const source = "#define BOTH(n) n=1; {unsigned char n; n=2;}\nvoid put(int x){BOTH(§x);}"
	if result := f.ask("definition", source); result != nil {
		t.Errorf("guessed a definition for a parameter also used as a local: %v", result)
	}
}

func TestArrayTypeOrder(t *testing.T) {
	f := newFixture(t)
	f.hover("unsigned char §pixels[2][3];", "unsigned char[2][3] pixels")
	f.hover("int (*§row)[5];", "int (*)[5] row")
	f.hover("int (*§callback)(unsigned int);", "int (*)(unsigned int) callback")
}

func TestTargetIncludeCompletion(t *testing.T) {
	f := newFixture(t)
	f.set(configName, "target='efm8bb3'")
	f.items("#include <§", []string{"device.h", "efm8bb3.h", "stdint.h"}, []string{"efm8sb1.h", "board/", "threads.h"})
	f.set(configName, "target='efm8sb1'\nmax-threads=2")
	f.items("#include <§", []string{"device.h", "efm8sb1.h", "board/", "threads.h"}, []string{"efm8bb3.h"})
	f.items("#include <djnz51/§", []string{"threads.h"}, nil)
	f.set(configName, "target='classic'")
	f.items("#include <§", []string{"stdint.h"}, []string{"device.h", "efm8sb1.h", "efm8ub2.h", "board/"})
	// User headers have their own availability rules even with these names.
	f.set("efm8sb1.h", "#define STAND_IN 7")
	f.items("#include \"efm§", []string{"efm8sb1.h"}, []string{"efm8bb3.h"})
}

func TestIncludeCompletionRange(t *testing.T) {
	f := newFixture(t)
	f.set("dir/😀 header.h", "")
	f.set("dir/😀other.h", "")
	items := f.ask("completion", "int a;\r\n#include \"dir/😀 §\"").([]object)
	if len(items) != 1 || items[0]["label"] != "😀 header.h" {
		t.Fatal(items)
	}
	edit := items[0]["textEdit"].(object)
	if edit["range"] != (span{position{1, 14}, position{1, 17}}) || edit["newText"] != "😀 header.h" {
		t.Fatal(edit)
	}
}

func TestMacroBodyDefinition(t *testing.T) {
	for _, flag := range []string{"NDEBUG", "DEBUG"} {
		t.Run(flag, func(t *testing.T) {
			f := newFixture(t)
			f.set(configName, "target='efm8sb1'\ndefines=['"+flag+"']\nsources=['main.c']")
			f.set("main.c", "#include \"log.h\"\nvoid main(void){log(1);}")
			uri := f.set("log.h", `#ifndef LOG_H
#define LOG_H
#ifdef DEBUG
#include <stdio.h>
#define log(x) printf("%d", x)
#else
#define log(x) ((void)0)
#endif
#endif`)
			params, _ := json.Marshal(object{"textDocument": object{"uri": uri}, "position": position{4, 17}})
			got, err := f.c.query(t.Context(), f.docs, "textDocument/definition", params)
			if err != nil {
				t.Fatal(err)
			}
			if got == nil || !strings.HasSuffix(got.(object)["uri"].(string), "/stdio.h") {
				t.Fatal(got)
			}
			line := 6
			if flag == "DEBUG" {
				line = 4
			}
			f.definition("#include \"log.h\"\nvoid main(void){§log(1);}", uri, position{line, 8})
		})
	}
}

func TestSkippedBranchDefinition(t *testing.T) {
	f := newFixture(t)
	src := "#if 1\nint a;\n#elif 0\nint b;\n#else\n#if 0\nint c;\nint f(void){return §c;}\n#endif\n#endif"
	f.definition(src, fileURI(filepath.Join(f.root, "main.c")), position{6, 4})
	for _, text := range []string{"#define call(printf) §printf(1)", "#define str \"§printf(1)\"", "#define call(x) // §printf(1)"} {
		if got := f.ask("definition", "#include <stdio.h>\n"+text+"\n"); got != nil {
			t.Fatal(got)
		}
	}
}
