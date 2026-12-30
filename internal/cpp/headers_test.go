package cpp

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestTargetHeaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.c")
	writeFile(t, path, `#include <stdint.h>
#include "stdint.h"
#include <stddef.h>
#include <stddef.h>
#include <stdbool.h>
#include <limits.h>
uint8_t byte_max = UINT8_MAX;
uint16_t word_max = UINT16_MAX;
uint32_t long_max = UINT32_MAX;
int16_t word_min = INT16_MIN;
size_t count = SIZE_MAX;
#if INT24_MAX != 8388607 || INT24_MIN != -8388608 || UINT24_MAX != 16777215 || -1 < UINT24_MAX
#error invalid 24-bit limits
#endif
ptrdiff_t delta = PTRDIFF_MIN;
bool flag = true;
int null_value = NULL;
int widths[] = {BOOL_WIDTH, CHAR_BIT, CHAR_WIDTH, UCHAR_WIDTH, INT_WIDTH, UINT_WIDTH, ULONG_WIDTH};
int exact[] = {UINT8_WIDTH, INT16_WIDTH, UINT16_WIDTH, UINT32_WIDTH, PTRDIFF_WIDTH, SIZE_WIDTH};
int limits[] = {BOOL_MAX, CHAR_MIN, CHAR_MAX, UCHAR_MAX, INT_MIN, INT_MAX, UINT_MAX, ULONG_MAX};
int8_t signed_limits[] = {INT8_MIN, INT8_MAX, SCHAR_MIN, SCHAR_MAX, INT8_WIDTH, SCHAR_WIDTH};
int32_t long_limits[] = {INT32_MIN, INT32_MAX, LONG_MIN, LONG_MAX, INT32_WIDTH, LONG_WIDTH};
#if !defined(true) || !defined(false) || !defined(bool) || !true || false
#error missing boolean macros
#endif
`)
	for range 2 {
		got := process(t, path, nil, nil)
		for _, sub := range []string{
			"typedef signed char int8_t;", "typedef unsigned char uint8_t;", "typedef unsigned int uint16_t;", "typedef unsigned long uint32_t;", "typedef int int16_t;",
			"typedef unsigned int size_t;", "typedef __int24 ptrdiff_t;",
			"typedef long int32_t;", "int32_t long_limits[] = {(-2147483647L - 1L), 2147483647L, (-2147483647L - 1L), 2147483647L, 32, 32};",
			"int8_t signed_limits[] = {(-127 - 1), 127, (-127 - 1), 127, 8, 8};",
			"uint8_t byte_max = 255;", "uint16_t word_max = 65535U;", "uint32_t long_max = 4294967295UL;",
			"int16_t word_min = (-32767 - 1);", "size_t count = 65535U;", "ptrdiff_t delta = (-((__int24)8388607L) - 1);",
			"_Bool flag = 1;", "int null_value = 0;", "{1, 8, 8, 8, 16, 16, 32}", "{8, 16, 16, 32, 24, 16}",
			"{1, 0, 255, 255, (-32767 - 1), 32767, 65535U, 4294967295UL}",
			`#line 1 "<djnz51/limits.h>"`, fmt.Sprintf("#line 7 %q", path),
		} {
			if strings.Count(got, sub) != 1 {
				t.Fatalf("expected one %q in:\n%s", sub, got)
			}
		}
	}
}

func TestTargetHeaderPriority(t *testing.T) {
	dir := t.TempDir()
	inc := filepath.Join(dir, "inc")
	path := filepath.Join(dir, "main.c")
	writeFile(t, filepath.Join(dir, "stdint.h"), "int local;\n")
	writeFile(t, filepath.Join(inc, "stdint.h"), "int project;\n")
	writeFile(t, path, "#include \"stdint.h\"\n#include <stdint.h>\n")
	for _, tc := range []struct {
		dirs             []string
		project, builtin int
	}{
		{[]string{inc}, 1, 0}, {nil, 0, 1},
	} {
		got := process(t, path, tc.dirs, nil)
		if strings.Count(got, "int local;") != 1 || strings.Count(got, "int project;") != tc.project || strings.Count(got, "typedef unsigned char uint8_t;") != tc.builtin {
			t.Fatalf("unexpected header selection:\n%s", got)
		}
	}
}

func TestTargetHeadersRequireExactName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.c")
	for _, name := range []string{"../stdint.h", "other/../stdint.h", "./stdint.h", "/stdint.h", "include/stdint.h", "missing.h", "djnz51/../threads.h", ""} {
		writeFile(t, path, fmt.Sprintf("#include <%s>\n", name))
		if _, err := Process(path, nil, nil); err == nil || !strings.Contains(err.Error(), path+":1:") {
			t.Errorf("include %q: got %v", name, err)
		}
	}
}

func TestIntrinsicPrototype(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pause.c")
	writeFile(t, path, `#include <djnz51.h>
#ifdef nop
#error unexpected short name
#endif
extern void djnz51_nop(void);
#define NOP() djnz51_nop()
void pause(void) { NOP(); }
`)
	got := process(t, path, nil, nil)
	if !strings.Contains(got, "extern void __djnz51_nop(void);") || !strings.Contains(got, "void pause(void) { __djnz51_nop(); }") {
		t.Fatal(got)
	}
}

// The shared header must hide 24-bit extensions when __DJNZ51__ is absent.
func TestSharedStdintHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.c")
	writeFile(t, path, `#undef __DJNZ51__
#include <stdint.h>
#ifdef UINT24_MAX
#error unexpected djnz51 extension
#endif
uint32_t value;
`)
	out, err := Process(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "__int24") || !strings.Contains(string(out), "typedef unsigned long uint32_t;") {
		t.Fatal(string(out))
	}
}

func TestComputedIncludesAndFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "check.c")
	header := filepath.Join(dir, "name.h")
	writeFile(t, header, "__FILE__\n")
	writeFile(t, path, `#
#define HEADER(file) #file
#include HEADER(name.h)
#define limits missing
#include <limits.h>
#if SHRT_MAX != 32767 || __STDC_HOSTED__ || defined(__STDC_NO_VLA__)
#error wrong target
#endif
__FILE__ __LINE__
`)
	got := process(t, path, nil, nil)
	if !strings.Contains(got, fmt.Sprintf("\n%q\n", header)) || !strings.Contains(got, fmt.Sprintf("\n%q 9\n", path)) {
		t.Fatalf("%s", got)
	}
}

func TestPresumedLocations(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "input.c")
	writeFile(t, filepath.Join(dir, "real.h"), "#line 41 \"child\"\n__LINE__ __FILE__\n")
	writeFile(t, path, `#define ORIGIN 700
#line ORIGIN "virtual/path.c"
#include "real.h"
__FILE__ __LINE__
#line 9
__LINE__ \
__FILE__
__LINE__
#if 0
#line -1
#endif
__LINE__
`)
	got := process(t, path, nil, nil)
	for _, part := range []string{`41 "child"`, `#line 701 "virtual/path.c"`, `"virtual/path.c" 701`, `9 "virtual/path.c"`, "\n11\n", "\n15\n"} {
		if !strings.Contains(got, part) {
			t.Fatalf("missing %q in %s", part, got)
		}
	}
	for _, bad := range []string{"", "0", "2147483648", "1u", "1 path", `7 "ok" extra`} {
		writeFile(t, path, "#line 4 \"virtual\"\n#line "+bad+"\n")
		if _, err := Process(path, nil, nil); err == nil || !strings.Contains(err.Error(), "virtual:4: invalid #line") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

func TestTranslationMacrosAndPragma(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "3661")
	dir := t.TempDir()
	path := filepath.Join(dir, "test.c")
	writeFile(t, filepath.Join(dir, "once.h"), `#define PR(x) _Pragma(#x)
PR(once)
int included;
`)
	writeFile(t, path, `#include "once.h"
#include "once.h"
#define STAMP __DATE__ " " __TIME__
const char stamp[]=STAMP;
PR(STDC FENV_ACCESS ON) int active;
_Pragma(
"STDC FP_CONTRACT OFF"
)
_Pragma("vendor unused \"argument\"")
const char text[]="_Pragma(123)";
int my_Pragma;
`)
	got := process(t, path, nil, nil)
	for _, want := range []string{"int included;", `"Jan  1 1970" " " "01:01:01"`, "int active;", `"_Pragma(123)"`, "int my_Pragma;"} {
		if strings.Count(got, want) != 1 {
			t.Fatalf("want one %s in %s", want, got)
		}
	}
	for _, bad := range []string{`_Pragma(once)`, `_Pragma("STDC FP_CONTRACT BAD")`, `_Pragma("once"`} {
		writeFile(t, path, bad)
		if _, err := Process(path, nil, nil); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestC11PredefinedMacros(t *testing.T) {
	path := filepath.Join(t.TempDir(), "macros.c")
	writeFile(t, path, `
#if defined(__STDC_ISO_10646__) || defined(__STDC_IEC_559__) || defined(__STDC_IEC_559_COMPLEX__) || defined(__STDC_LIB_EXT1__) || defined(__STDC_ANALYZABLE__)
#error unexpected optional conformance claim
#endif
#if defined(__DJNZ51_THREADS) == defined(__STDC_NO_THREADS__)
#error incorrect thread availability
#endif
#ifdef __STDC_NO_THREADS__
#if __STDC_NO_THREADS__ != 1
#error invalid feature macro
#endif
#endif
`)
	process(t, path, nil, nil)
	process(t, path, nil, []string{"__DJNZ51_THREADS=2"})
	for _, name := range []string{"__STDC__", "__STDC_VERSION__", "__STDC_HOSTED__", "__LINE__", "__FILE__", "__DATE__", "__TIME__"} {
		for _, directive := range []string{"#undef " + name, "#define " + name + " 0"} {
			writeFile(t, path, directive+"\n")
			if _, err := Process(path, nil, nil); err == nil {
				t.Errorf("accepted %s", directive)
			}
		}
	}
}

func TestConstevalAssertHostFallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "host.c")
	writeFile(t, path, `#undef __DJNZ51__
#include <djnz51.h>
void f(void) {
    djnz51_consteval_assert(++counter);
    djnz51_consteval_assert(++counter, "message");
}
`)
	got := process(t, path, nil, nil)
	if strings.Count(got, "((void)0)") != 2 || strings.Contains(got, "counter") {
		t.Fatal(got)
	}
}
