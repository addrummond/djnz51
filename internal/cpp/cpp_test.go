package cpp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func process(t *testing.T, path string, includes, defines []string) string {
	t.Helper()
	output, err := Process(path, includes, defines)
	if err != nil {
		t.Fatal(err)
	}
	return string(output)
}

func TestObjectAndFunctionMacros(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.c")
	writeFile(t, path, "#define LIMIT 10\n#define ADD(a,b) ((a) + (b))\nint x = ADD(LIMIT, 2);\n")
	got := process(t, path, nil, nil)
	if !strings.Contains(got, "int x = ((10) + (2));") {
		t.Fatalf("unexpected output:\n%s", got)
	}
	if strings.Count(got, "\n") != 4 {
		t.Fatalf("line count changed: %q", got)
	}
}

func TestMacrosIgnoreStringsCommentsAndIdentifierParts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.c")
	writeFile(t, path, "#define X 9\n#define F(a) a\nchar *s = \"X F(2)\"; // X\nint X2 = X; /* F(X) */\n")
	got := process(t, path, nil, nil)
	for _, expected := range []string{`"X F(2)"`, "int X2 = 9;"} {
		if !strings.Contains(got, expected) {
			t.Errorf("output missing %q:\n%s", expected, got)
		}
	}
}

func TestFunctionMacroNestedArgumentsAndRecursionGuard(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.c")
	writeFile(t, path, "#define ID(x) x\n#define SELF SELF\nint x = ID(ID(3)); int y = SELF;\n")
	got := process(t, path, nil, nil)
	if !strings.Contains(got, "int x = 3; int y = SELF;") {
		t.Fatalf("unexpected output:\n%s", got)
	}
}

func TestFunctionMacroSubstitutionIsSimultaneous(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.c")
	writeFile(t, path, "#define DIFF(a,b) a-b\nint n = DIFF(b,a);\n")
	got := process(t, path, nil, nil)
	if !strings.Contains(got, "int n = b-a;") {
		t.Fatalf("macro parameters were substituted sequentially:\n%s", got)
	}
}

func TestHexPreprocessingNumberDoesNotExpandSuffixLetters(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.c")
	writeFile(t, path, "#define xff 7\nint n = 0xff;\n")
	got := process(t, path, nil, nil)
	if !strings.Contains(got, "int n = 0xff;") {
		t.Fatalf("hexadecimal preprocessing number was modified:\n%s", got)
	}
}

func TestConditionalsAndCommandLineDefines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.c")
	writeFile(t, path, "#ifdef ENABLE\nint yes;\n#else\nint no;\n#endif\n#ifndef MISSING\nint missing;\n#endif\n#if 0\nnope\n#else\nint one;\n#endif\n")
	got := process(t, path, nil, []string{"ENABLE"})
	for _, expected := range []string{"int yes;", "int missing;", "int one;"} {
		if !strings.Contains(got, expected) {
			t.Errorf("missing %q:\n%s", expected, got)
		}
	}
	if strings.Contains(got, "int no;") || strings.Contains(got, "nope") {
		t.Fatalf("inactive branch leaked:\n%s", got)
	}
}

func TestIncludeGuardsAndIncludeSearch(t *testing.T) {
	dir := t.TempDir()
	include := filepath.Join(dir, "inc")
	writeFile(t, filepath.Join(include, "guard.h"), "#ifndef GUARD_H\n#define GUARD_H\n#define VALUE 7\nint included;\n#endif\n")
	main := filepath.Join(dir, "main.c")
	writeFile(t, main, "#include <guard.h>\n#include \"guard.h\"\nint value = VALUE;\n")
	got := process(t, main, []string{include}, nil)
	if strings.Count(got, "int included;") != 1 || !strings.Contains(got, "int value = 7;") {
		t.Fatalf("include guard or macro state failed:\n%s", got)
	}
	if !strings.Contains(got, "#line 1 ") || !strings.Contains(got, "#line 3 ") {
		t.Fatalf("missing source line markers:\n%s", got)
	}
}

func TestIncludeMacrosArePerTranslationUnit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.c")
	writeFile(t, path, "#define VALUE 1\nint value = VALUE;\n")
	first := process(t, path, nil, nil)
	writeFile(t, path, "int value = VALUE;\n")
	second := process(t, path, nil, nil)
	if !strings.Contains(first, "int value = 1;") || !strings.Contains(second, "int value = VALUE;") {
		t.Fatalf("macro state leaked:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

func TestUndefAndMacroArguments(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.c")
	writeFile(t, path, "#define M(x,y) x + y\nint n = M(1, (2, 3));\n#undef M\nint M = 4;\n")
	got := process(t, path, nil, nil)
	if !strings.Contains(got, "int n = 1 + (2, 3);") || !strings.Contains(got, "int M = 4;") {
		t.Fatalf("unexpected macro output:\n%s", got)
	}
}

func TestErrorsHaveLocation(t *testing.T) {
	dir := t.TempDir()
	tests := map[string]string{
		"unsupported": "#error no\n", "bad if": "#if X ==\n#endif\n", "bad else": "#else\n",
		"missing endif": "#ifdef X\n", "bad macro": "#define F(a,a) a\n", "bad include": "#include \"missing.h\"\n",
		"wrong arity": "#define F(x) x\nint n = F(1,2);\n",
	}
	for name, source := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name+".c")
			writeFile(t, path, source)
			_, err := Process(path, nil, nil)
			if err == nil || !strings.Contains(err.Error(), path+":") {
				t.Fatalf("error = %v, expected source location", err)
			}
		})
	}
}

func TestDirectivesInsideBlockCommentsAreIgnored(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.c")
	writeFile(t, path, "/* open\n#define HIDDEN 1\n*/\nint x = HIDDEN;\n")
	got := process(t, path, nil, nil)
	if !strings.Contains(got, "int x = HIDDEN;") {
		t.Fatalf("comment text affected directives:\n%s", got)
	}
}

func TestLineSplicing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.c")
	writeFile(t, path, "#define VAL\\\r\nUE 42 // hidden \\\nmore\nVALUE __LINE__\n")
	got := process(t, path, nil, nil)
	if !strings.HasPrefix(got, "\n\n\n42 4\n") {
		t.Fatal(got)
	}
}

func TestConditionalGroups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.c")
	writeFile(t, path, `#define RATE 40833U
#if MISSING
#if +
#error inactive
#endif
#elif(RATE == 40833 && 0x42uL != 0)
ok
#elif +
#error inactive
#else
#error inactive
#endif
`)
	if got := strings.TrimSpace(process(t, path, nil, nil)); got != "ok" {
		t.Fatal(got)
	}
}

func TestExpansionBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.c")
	writeFile(t, path, "#define NEG -\n#define F(xff) 0xff-xff\nint n = 4 NEG-2;\nint m = F(-1);\n")
	got := process(t, path, nil, nil)
	if !strings.Contains(got, "4 - -2") || !strings.Contains(got, "0xff- -1") {
		t.Fatal(got)
	}
}

func TestMultilineInvocation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.c")
	writeFile(t, path, `#define SUM(a,b) a+b
SUM(1, // comment
   SUM(2,
   3))
__LINE__
`)
	if got := process(t, path, nil, nil); got != "\n1+2+3\n\n\n5\n\n" {
		t.Fatalf("%q", got)
	}
}

func TestRescanMacroAcrossReplacementBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.c")
	writeFile(t, path, `unsigned int adjust(unsigned int x) {return x+1;}
#define adjust(x) ((x)+2)
#define APPLY adjust
#define INDIRECT APPLY
#define ID(x) x
#define AGAIN(x) AGAIN
#define PICK() adjust
volatile unsigned int v;
void main(void){ v = APPLY(4); }
INDIRECT (5) ID(adjust)(6) PICK()(7)
APPLY(APPLY(8)) APPLY(9)
AGAIN(1)(2) (adjust)(10)
APPLY(
11)
`)
	got := process(t, path, nil, nil)
	for _, want := range []string{"v = ((4)+2);", "((5)+2) ((6)+2) ((7)+2)", "((((8)+2))+2) ((9)+2)", "AGAIN(2) (adjust)(10)", "((11)+2)"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
}

func TestPragmaOnce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.c")
	writeFile(t, path, "#include \"a.h\"\n#include \"./a.h\"\n")
	writeFile(t, filepath.Join(dir, "a.h"), "#pragma once\n#include \"a.h\"\nint only_once;\n")
	for range 2 {
		if got := process(t, path, nil, nil); strings.Count(got, "only_once") != 1 {
			t.Fatal(got)
		}
	}
}

func TestListingConstantSpelling(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.c")
	writeFile(t, path, `#define FLAG (0x82u)
#define ALSO 130
#line 40 "shown.c"
a = FLAG;
b = FLAG + ALSO;
c = 130 + FLAG;
#undef FLAG
#define FLAG 7
d = FLAG;
`)
	var s Sources
	if _, err := ProcessWithSources(path, nil, nil, nil, &s); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		line  int
		value byte
		want  string
	}{{40, 130, "FLAG"}, {41, 130, ""}, {42, 130, ""}, {45, 7, "FLAG"}, {45, 130, ""}} {
		if got := s.ConstantName("shown.c", tc.line, tc.value); got != tc.want {
			t.Errorf("line %d value %d: got %q, want %q", tc.line, tc.value, got, tc.want)
		}
	}
}
