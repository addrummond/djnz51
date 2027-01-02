package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestUnitDependencies(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "part")
	other := filepath.Join(root, "partition")
	if got := workspaceRoot([]string{root, sub}, filepath.Join(other, "x.c")); got != root {
		t.Fatal(got)
	}
	if got := workspaceRoot([]string{sub, root}, filepath.Join(sub, "x.c")); got != sub {
		t.Fatal(got)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("shared.h", "disk")
	a := unitKey{root, "a.c", "first"}
	b := unitKey{root, "b.c", "first"}
	c := unitKey{other, "b.c", "second"}
	keys := []unitKey{a, b, c}
	open := snapshot{}
	var cache unitCache[string]
	run := func(wantCalls int, wantText string) {
		t.Helper()
		calls := 0
		next, e := checkUnits(t.Context(), open, keys, cache, func(_ context.Context, k unitKey, read func(string) ([]byte, error)) string {
			calls++
			if k.root == other {
				return k.config
			}
			_, _ = read(k.source)
			if k.source == "a.c" {
				if data, e := read("local.h"); e == nil {
					return string(data)
				}
			}
			data, e := read("shared.h")
			if e != nil {
				t.Fatal(e)
			}
			return string(data)
		})
		if e != nil || calls != wantCalls || next[a].value != wantText || len(next) != len(keys) {
			t.Fatal(calls, next, e)
		}
		cache = next
	}
	run(3, "disk")
	run(0, "disk")
	local := filepath.Join(root, "local.h")
	shared := filepath.Join(root, "shared.h")
	open[local] = document{Text: "new"}
	run(1, "new")
	open[shared] = document{Text: "unsaved"}
	run(1, "new")
	if cache[b].value != "unsaved" {
		t.Fatal(cache[b])
	}
	delete(open, local)
	run(1, "unsaved")
	write("shared.h", "disk change")
	run(0, "unsaved")
	delete(open, shared)
	run(2, "disk change")
	a.config = "changed"
	keys = []unitKey{a, b}
	run(1, "disk change")
	ctx, cancel := context.WithCancel(t.Context())
	open[shared] = document{Text: "editing"}
	next, e := checkUnits(ctx, open, keys, cache, func(context.Context, unitKey, func(string) ([]byte, error)) string {
		cancel()
		return "partial"
	})
	if !errors.Is(e, context.Canceled) || next != nil || cache[a].value != "disk change" {
		t.Fatal(next, e)
	}
}
