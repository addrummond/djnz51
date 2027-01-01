package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestInlineSeed(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DJNZ51_CACHE", "")
	for _, key := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(key, dir)
	}
	src := filepath.Join(dir, "main.c")
	lib := filepath.Join(dir, "lib.c")
	out := filepath.Join(dir, "out.hex")
	put := func(path, code string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(src, "void main(void){}")
	put(lib, "unsigned char x;")
	check := func(want uint64, args ...string) {
		t.Helper()
		if err := runDevice(append([]string{"-o", out}, args...)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out + ".map")
		if err != nil {
			t.Fatal(err)
		}
		var m struct{ InlineSeed *uint64 }
		if err := json.Unmarshal(data, &m); err != nil || m.InlineSeed == nil || *m.InlineSeed != want {
			t.Fatalf("expected InlineSeed %d in %s", want, data)
		}
	}
	check(1, src, lib)
	check(0, "-inline-seed", "0", src, lib)
	check(0, src, lib)
	put(src, "void main(void){for(;;){}}")
	check(0, lib, src)
	check(1, src)
	check(42, "-inline-seed=42", src, lib)
	t.Setenv("DJNZ51_CACHE", "off")
	check(1, src, lib)
	check(7, "-inline-seed", "7", src, lib)
	t.Setenv("DJNZ51_CACHE", "")
	check(42, src, lib)
	put(src, "void main(")
	if err := runDevice([]string{"-o", out, "-inline-seed", "8", src, lib}); err == nil {
		t.Fatal("accepted invalid source")
	}
	put(src, "void main(void){}")
	check(42, src, lib)
	check(1, "-inline-seed", "1", src, lib)
	check(1, src, lib)
	for _, value := range []string{"-1", "18446744073709551616", "xyz"} {
		if err := runDevice([]string{"-o", out, "-inline-seed", value, src}); err == nil {
			t.Fatalf("accepted seed %s", value)
		}
	}
}
