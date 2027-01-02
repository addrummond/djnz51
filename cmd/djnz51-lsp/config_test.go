package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSourceGlobs(t *testing.T) {
	f := newFixture(t)
	f.set(configName, `target = "efm8sb1"
sources = ["src/z.c"]
source_globs = ["lib/*.c", "./src/**/*.c", "src/*", "missing/**/*.c"]`)
	for _, name := range []string{"src/z.c", "src/a.c", "src/b/sub/file.c", "src/extra.h", "lib/x.c", "lib/sub/y.c", "src/dir.c/file.h"} {
		path := filepath.Join(f.root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	plan := planProjects([]string{f.root}, f.docs)
	if len(plan.issues) != 0 {
		t.Fatal(plan.issues)
	}
	var got []string
	for _, key := range plan.keys {
		got = append(got, filepath.ToSlash(strings.TrimPrefix(key.source, f.root+string(filepath.Separator))))
	}
	if want := []string{"src/z.c", "lib/x.c", "src/a.c", "src/b/sub/file.c"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestInvalidSourceGlobs(t *testing.T) {
	for _, pattern := range []string{"", "../*.c", "/src/*.c", "src/["} {
		_, err := loadConfig(t.TempDir(), "target='classic'\nsource_globs=['"+pattern+"']", false)
		if err == nil || !strings.Contains(err.Error(), "source_globs") {
			t.Errorf("pattern %q: %v", pattern, err)
		}
	}
}

func TestGlobDefinitionRefresh(t *testing.T) {
	f := newFixture(t)
	f.set(configName, "target='efm8sb1'\nsource_globs=['**/*.c']")
	const src = "int value(void); int get(void) { return §value(); }"
	main := fileURI(filepath.Join(f.root, "main.c"))
	f.definition(src, main, position{0, 4})
	path := filepath.Join(f.root, "lib", "impl.c")
	if err := os.Mkdir(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("int value(void) { return 42; }"), 0600); err != nil {
		t.Fatal(err)
	}
	f.definition(src, fileURI(path), position{0, 4})
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	f.definition(src, main, position{0, 4})
}
