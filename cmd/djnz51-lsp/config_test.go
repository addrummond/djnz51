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

func TestConfigPrecedence(t *testing.T) {
	f := newFixture(t)
	main := filepath.Join(f.root, "src", "main.c")
	f.set("src/main.c", "void main(void){}")
	names := []string{".djnz51.local.toml", ".git/djnz51.toml", "djnz51.toml", ".djnz51.toml"}
	for _, name := range names {
		f.set(name, "target='efm8sb1'\nincludes=['inc']\nsources=['src/main.c']\n# "+name)
	}
	check := func(root, name string) {
		t.Helper()
		got := planProjects(f.c.roots, f.docs)
		p := got.projects[root]
		if len(got.issues) != 0 || p == nil || !strings.HasSuffix(p.raw, "# "+name) || got.owners[main] != root {
			t.Fatalf("expected %s under %s, got %+v, issues %v", name, root, p, got.issues)
		}
		if len(p.Includes) != 1 || p.Includes[0] != filepath.Join(root, "inc") {
			t.Fatal(p.Includes)
		}
	}
	f.set("src/.djnz51.toml", "target='classic'\nincludes=['inc']\n# nested")
	check(filepath.Dir(main), "nested")
	delete(f.docs, filepath.Join(f.root, "src", ".djnz51.toml"))
	for _, name := range names {
		check(f.root, name)
		uri := f.set(name, "target='invalid'")
		got := planProjects(f.c.roots, f.docs)
		if len(got.issues[uri]) == 0 || got.projects[f.root] != nil {
			t.Fatal(name, got.issues)
		}
		delete(f.docs, filepath.Join(f.root, name))
	}
}

func TestGitDirectoryConfig(t *testing.T) {
	for _, kind := range []string{"directory", "absolute", "relative"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			git := filepath.Join(f.root, ".git")
			dir := git
			if kind != "directory" {
				dir = t.TempDir()
				ref := dir
				if kind == "relative" {
					var err error
					ref, err = filepath.Rel(f.root, dir)
					if err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(git, []byte("gitdir: "+ref+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, configName)
			if err := os.WriteFile(path, []byte("target='efm8sb1'\nsources=['src/lib.c']"), 0600); err != nil {
				t.Fatal(err)
			}
			f.set(configName, "target='invalid'")
			f.set("main.c", "void main(void){}")
			got := planProjects(f.c.roots, f.docs)
			if len(got.issues) != 0 || len(got.keys) != 2 || got.keys[0].source != filepath.Join(f.root, "src", "lib.c") {
				t.Fatal(got)
			}
			f.docs[path] = buffer(path, "target='classic'")
			got = planProjects(f.c.roots, f.docs)
			if len(got.projects) != 1 || got.projects[f.root].Target != "classic" {
				t.Fatal(got)
			}
		})
	}
}
