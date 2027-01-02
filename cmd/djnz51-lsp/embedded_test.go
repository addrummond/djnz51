package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEmbeddedCache(t *testing.T) {
	base := filepath.Join(t.TempDir(), "special # 😃")
	t.Setenv("XDG_CACHE_HOME", base)
	t.Setenv("HOME", base)
	t.Setenv("LocalAppData", base)
	for _, name := range []string{".", "../h", "/etc/passwd", "a\\h", "C:/h", "x\x00"} {
		if _, e := materialize(name, nil); e == nil {
			t.Fatalf("accepted %q", name)
		}
	}
	put := func(contents string) string {
		uri, e := materialize("lib/std.h", []byte(contents))
		if e != nil {
			t.Fatal(e)
		}
		path, e := pathOf(uri)
		if e != nil {
			t.Fatal(e)
		}
		if ok, e := filepath.Rel(base, path); e != nil || !filepath.IsLocal(ok) {
			t.Fatal(path, e)
		}
		if b, e := os.ReadFile(path); e != nil || string(b) != contents {
			t.Fatal(string(b), e)
		}
		return path
	}
	p := put("one")
	if put("two") == p || put("one") != p {
		t.Fatal("unstable versions")
	}
	info, e := os.Stat(p)
	if e != nil || info.Mode().Perm()&0222 != 0 {
		t.Fatal(info, e)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if e := os.Remove(p); e != nil {
		t.Fatal(e)
	}
	other := filepath.Join(base, "other")
	if e := os.WriteFile(other, []byte("private"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(other, p); e != nil {
		t.Fatal(e)
	}
	put("one")
	if b, e := os.ReadFile(other); e != nil || string(b) != "private" {
		t.Fatal(string(b), e)
	}
}
