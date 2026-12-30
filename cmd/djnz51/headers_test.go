package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTargetIntegerLayout(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "types.c")
	const src = `#include <stdint.h>
#include <stddef.h>
#include <limits.h>
#if INT_FAST8_MIN != -128 || UINT_LEAST16_MAX != 65535U || UINT_FAST32_MAX != UINT32_C(4294967295)
#error invalid integer limits
#endif
_Static_assert(sizeof(uint_fast8_t)==1 && sizeof(int_least16_t)==2 && sizeof(uint_least32_t)==4,"width");
_Static_assert(UINT8_C(0)-1 < 0 && UINT16_C(0)-1 > 0,"promotions");
_Static_assert(sizeof(INT32_C(1))==4 && UINT32_C(0)-1==UINT32_MAX,"suffixes");
_Static_assert(_Alignof(max_align_t)==1 && sizeof(wchar_t)==2,"layout");
void main(void) {}
`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-o", filepath.Join(dir, "out.hex"), path}
	if err := runDevice(args); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#line 77 \"mapped.c\"\nint n = ;\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runDevice(args); err == nil || !strings.Contains(err.Error(), "mapped.c:77:") {
		t.Fatal(err)
	}
}
