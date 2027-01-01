package cpp

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestConditionArithmetic(t *testing.T) {
	p := processor{macros: map[string]*macro{"RATE": {body: "1200UL"}}}
	for _, expr := range []string{
		"'ab' == 0x6162 && 'abc' == 0x6263", "defined(RATE) && (RATE / 100 + 1) * 2 == 26",
		"1'2 == 12 && 0xA'B == 171 && 0b1'0 == 2 && 0'77 == 63",
		"1 + 2 * 3 << 2 == 28 && 10 - 5 - 2 == 3",
		"(-7 / 3 == -2) && (-7 % 3 == -1) && (-8 >> 2 == -2)",
		"4 >= 4 && 5 > 1 && 2 <= 2 && -1 < 0",
		"(1 | 6 ^ 3 & 2) == 5 && (~0 & 0377) == 255",
		"(-1 > 1U) && (0xffffffffffffffffULL + 1 == 0)",
		"0xffffffff + 1 == 4294967296 && 65535U + 1 > 65535",
		"true ? 0 ? 0 : 1 : 0", "0 ? 0 : 1 ? 1 : 0",
		"(1 ? -1 : 0U) > 0 && (0 ? 1U : -1) > 0",
		"UNDEFINED || !false && +2", "1 || (1 / 0)", "!(0 && 1%0)",
		"1 ? 4 : 1<<99", "0 ? 1/0 : 3",
		`'A' == 65 && '\n' == 012 && '\x41' == '\101' && '\'' == 39`,
	} {
		if v, err := p.condition(expr); err != nil || !v {
			t.Errorf("%s: %v, %v", expr, v, err)
		}
	}
	for _, expr := range []string{"0", "0 ? 1 : 0", "0 || 0 && 1", "!defined RATE", "0 && 1/0", "-1 < 0U", "0x7fffffffffffffff < -1"} {
		if v, err := p.condition(expr); err != nil || v {
			t.Errorf("%s: %v, %v", expr, v, err)
		}
	}
}

func TestInvalidConditions(t *testing.T) {
	p := processor{}
	for _, expr := range []string{"1 / 0", "1%0", "0 ? 1 : 1/0", "1 && (1 / 0)", "1||()", "1?0", "1<<-1", "0>>64", "1<<63", "1 ? 2 : !", "08", "0o10", "0x1p+2", "0b2", "1i24", "0xffffffui24", "1lL", "--1", "++1", "2 +", "0x", "1'u", "1''2", "0x'a", "0b'1", "'\\x100'", "'a", "9223372036854775807+1", "-9223372036854775807 - 2", "9223372036854775807*2", "(-9223372036854775807-1)/-1", strings.Repeat("!", maxExpansionDepth+1) + "1"} {
		if _, err := p.condition(expr); err == nil {
			t.Errorf("accepted %q", expr)
		}
	}
}

func TestGuardMacros(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guard.c")
	writeFile(t, path, `#include <limits.h>
#define MASK(n) ((1U << (n)) - 1U)
#if INT_MIN >= 0
#error bad signed range
#elif MASK(CHAR_BIT) == UCHAR_MAX && MASK(INT_WIDTH) == UINT_MAX
int ok;
#else
#error invalid widths
#endif
`)
	if got := process(t, path, nil, nil); !strings.Contains(got, "int ok;") {
		t.Fatal(got)
	}
}

func TestDefinedConditions(t *testing.T) {
	p := processor{macros: map[string]*macro{"ENABLED": {body: "1"}, "DISABLED": {body: "0"}}}
	for raw, want := range map[string]bool{"defined ENABLED && !defined(MISSING)": true, "!defined DISABLED": false, "(0 || ENABLED) && defined(DISABLED)": true, "1 || 0 && 0": true, "defined(MISSING) || DISABLED": false} {
		v, err := p.condition(raw)
		if err != nil || v != want {
			t.Errorf("%s: %v %v", raw, v, err)
		}
	}
	for _, raw := range []string{"defined(1)", "defined(", "defined(ENABLED", "0 ||", "1 && 0 1", "1 || (0"} {
		if _, err := p.condition(raw); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestBooleanConditionWarnings(t *testing.T) {
	var warnings, out strings.Builder
	p := processor{macros: map[string]*macro{}, warnings: &warnings}
	err := p.processFile("test.c", []byte(`#define FLAG true
#line 40 "virtual.c"
#if true
yes
#elif false
unreachable
#endif
#if defined(true)
unreachable
#elif !false && FLAG
also_yes
#endif
#if 1 || FLAG
short_circuit
#endif
#if 0
#if true
unreachable
#endif
#endif
#define true 1
#define false 0
#if true && !false
numeric
#endif
`), nil, &out)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(strings.Fields(out.String()), " "); got != `#line 40 "virtual.c" yes also_yes short_circuit numeric` {
		t.Fatal(got)
	}
	lines := strings.Split(strings.TrimSpace(warnings.String()), "\n")
	want := []string{"virtual.c:40: warning: true ", "virtual.c:47: warning: false ", "virtual.c:50: warning: true "}
	if len(lines) != len(want) {
		t.Fatal(lines)
	}
	for i, prefix := range want {
		if !strings.HasPrefix(lines[i], prefix) || !strings.Contains(lines[i], "C11") {
			t.Errorf("got %q, want %q", lines[i], prefix)
		}
	}
}
