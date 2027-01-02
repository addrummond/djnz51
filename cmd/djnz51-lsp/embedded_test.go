package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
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

func TestCachedHeaderNavigation(t *testing.T) {
	f := newFixture(t)
	f.set(configName, "target='efm8sb1'")
	open := func(name string) (string, string) {
		t.Helper()
		text, err := cpp.HeaderText(name)
		if err != nil {
			t.Fatal(err)
		}
		uri, err := materialize(name, []byte(text))
		if err != nil {
			t.Fatal(err)
		}
		path, err := pathOf(uri)
		if err != nil {
			t.Fatal(err)
		}
		f.docs[path] = buffer(path, text)
		return path, text
	}
	ask := func(method, path, text, token string) object {
		t.Helper()
		pos, err := location(text, strings.Index(text, token))
		if err != nil {
			t.Fatal(err)
		}
		params, _ := json.Marshal(object{"textDocument": object{"uri": fileURI(path)}, "position": pos})
		got, err := f.c.query(t.Context(), f.docs, "textDocument/"+method, params)
		if err != nil || got == nil {
			t.Fatal(method, token, got, err)
		}
		return got.(object)
	}
	f.set("main.c", "#include <stdio.h>\nvoid main(void) { printf(\"ok\"); }")
	stdio, text := open("stdio.h")
	got := ask("definition", stdio, text, "vprintf(")
	format, impl := open("djnz51/format.h")
	if got["uri"] != fileURI(format) {
		t.Fatal(got)
	}
	for _, path := range []string{filepath.Join(f.root, "main.c"), stdio} {
		delete(f.docs, path)
		h := ask("hover", format, impl, "vprintf(")
		label := h["contents"].(object)["value"].(string)
		if !strings.Contains(label, "vprintf") || !strings.Contains(label, "unsigned int args") {
			t.Fatal(label)
		}
		if ds := f.c.check(t.Context(), f.docs)[fileURI(format)]; len(ds) != 0 {
			t.Fatal(ds)
		}
	}
}
