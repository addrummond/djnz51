package mcs51

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/target"
)

// Firmware definitions must not change the private arithmetic or output
// providers, even if they use the same names as runtime parameters.
func TestRuntimeMacroIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "firmware.c")
	if err := os.WriteFile(path, []byte(`#include <stdio.h>
volatile float x;
volatile unsigned n;
void main(void) {
    x = x / n;
    putchar('A');
}`), 0600); err != nil {
		t.Fatal(err)
	}
	dev, err := target.Parse("efm8sb10f8g")
	if err != nil {
		t.Fatal(err)
	}
	for _, opts := range []Options{{Target: dev, Semihosting: 32}, {Target: dev, C2D: C2DPico}} {
		compile := func(defines ...string) Output {
			t.Helper()
			out, err := CompileFilesWithOptions([]string{path}, nil, defines, opts)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		want := compile()
		got := compile("FP_BITS=48", "WORD=void", "NORMAL_RHS=1", "CAST_NAME=wrong", "FROM=void", "TO=void", "CAPACITY=1", "C2D_DELAY=99")
		if !maps.Equal(got.Image, want.Image) {
			t.Fatalf("firmware macros changed runtime code with semihosting=%d C2D=%d", opts.Semihosting, opts.C2D)
		}
	}
}
