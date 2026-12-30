package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestClangDatabase(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", "")
	db := filepath.Join(dir, "editor config")
	file := filepath.Join(dir, "source file.c")
	if err := os.WriteFile(file, []byte("void main(void) {}"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-clang-db", db, "-I" + dir, "-DNAME=two words", "-clang-arg", "-Wconversion", file, "other.c"}
	for range 2 {
		if err := runDevice(args); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(db, "compile_commands.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cmds []struct {
		Directory, File string
		Arguments       []string
	}
	if err := json.Unmarshal(data, &cmds); err != nil || len(cmds) != 2 {
		t.Fatalf("%v: %s", err, data)
	}
	for i, c := range cmds {
		if !filepath.IsAbs(c.Directory) || !filepath.IsAbs(c.File) || c.Arguments[len(c.Arguments)-1] != c.File || filepath.Base(c.File) != filepath.Base(args[len(args)-2+i]) {
			t.Fatalf("bad paths: %+v", c)
		}
		for _, flag := range []string{"--target=msp430", "-D__EFM8SB10F8G__=1", "-DNAME=two words", "-Wconversion", dir, "-fsyntax-only"} {
			if !slices.Contains(c.Arguments, flag) {
				t.Errorf("missing %q in %v", flag, c.Arguments)
			}
		}
	}
	if err := os.WriteFile(path, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runDevice(args); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("foreign database: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "[]" {
		t.Fatalf("foreign database changed: %s %v", data, err)
	}
	for _, bad := range [][]string{{"-clang", "-o", "out.hex", file}, {"-clang-arg=-Werror", file}, {"-clang", "-clang-analyze", file}, {"-clang-db", db}} {
		if err := runDevice(bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}

func TestClangIntegration(t *testing.T) {
	if os.Getenv("DJNZ51_TEST_CLANG") == "" {
		t.Skip("set DJNZ51_TEST_CLANG=1 to run with Clang")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "test file.c")
	if err := os.WriteFile(filepath.Join(dir, "config.h"), []byte("#define PROJECT 7\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const src = `
#include <config.h>
#include <device.h>
#include <board/gpio.h>
#include <board/serial.h>
#include <board/config.h>
#include <limits.h>
#include <stdalign.h>
#include <stdatomic.h>
#include <stdarg.h>
#include <stddef.h>
#include <assert.h>
#include <stdbool.h>
#include <stdnoreturn.h>
#include <iso646.h>
#include <djnz51.h>
#if !__DJNZ51__ || !__CIP51__ || !__EFM8SB10F8G__ || __STDC_VERSION__ != 201112L || PROJECT != BUILD
#error incorrect configuration
#endif
static_assert(sizeof(int)==2 && sizeof(void*)==2 && sizeof(long)==4 && CHAR_MIN==0);
static_assert(sizeof(enum { LOW, HIGH }) == 1);
static_assert(offsetof(struct Pair { char c; int i; }, i) == 1);
static_assert(ATOMIC_CHAR_LOCK_FREE == 0);
[[djnz51::xdata]] uint24_t total;
inline unsigned char shared_value = 4;
inline unsigned char next_value(void) { static unsigned char x; return ++x; }
atomic_uint count;
atomic_flag lock = ATOMIC_FLAG_INIT;
[[djnz51::interrupt(TIMER0_VECTOR)]] void tick(void) {
    if (!atomic_flag_test_and_set(&lock)) {
        atomic_fetch_add(&count, 1);
        atomic_flag_clear(&lock);
    }
    P1_2 = true;
}
void f(int n, ...) {
    va_list ap;
    va_start(ap, n);
    total = va_arg(ap, unsigned int);
    va_end(ap);
    assert(n);
    djnz51_consteval_assert(BUILD == 7, "wrong build");
    __djnz51_consteval_assert(BUILD);
    nop();
    __asm__("SWAP A" : "+a"(P1));
}
`
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"-clang", "-clang-analyze"} {
		if err := runDevice([]string{mode, "-clang-db", dir, "-I", dir, "-DBUILD=7", "-clang-arg=-Werror", file}); err != nil {
			t.Fatal(err)
		}
	}
	if path, err := exec.LookPath("clangd"); err == nil {
		if out, err := exec.Command(path, "--check="+file, "--compile-commands-dir="+dir).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	if err := os.WriteFile(file, []byte("void f(void) { int unused; }"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runDevice([]string{"-clang", "-clang-arg=-Werror", file}); err == nil {
		t.Fatal("missing unused variable error")
	}
}
