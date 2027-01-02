package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/target"
)

func buffer(path, text string) document { return document{fileURI(path), 1, text} }
func TestProjectParity(t *testing.T) {
	for _, targetName := range []string{"efm8bb3", "efm8sb1"} {
		t.Run(targetName, func(t *testing.T) {
			root := t.TempDir()
			conf := fmt.Sprintf("target=%q\nsources=['src/main.c']\nincludes=['inc']\ndefines=['USER=7']\nmax-threads=2\nstdout='semihosting'\n", targetName)
			p, e := loadConfig(root, conf, false)
			if e != nil {
				t.Fatal(e)
			}
			path := filepath.Join(root, "src", "main.c")
			header := filepath.Join(root, "inc", "app.h")
			text := "#include <app.h>\nUSER __DJNZ51_THREADS __DJNZ51_SEMIHOSTING __CIP51__ __DJNZ51_FAR_POINTERS__\n"
			overlay := map[string][]byte{path: []byte(text), header: []byte("USER\n")}
			if len(p.Sources) != 1 || p.Sources[0] != path {
				t.Fatal(p)
			}
			got, e := cpp.ProcessOverlay(path, p.Includes, p.Defines, overlay)
			if e != nil {
				t.Fatal(e)
			}
			dev, _ := target.Parse(targetName)
			cli := append(dev.Defines(), "USER=7", "__DJNZ51_SEMIHOSTING=1", "__DJNZ51_THREADS=2")
			want, e := cpp.ProcessOverlay(path, []string{filepath.Dir(header)}, cli, overlay)
			if e != nil || !bytes.Equal(got, want) || !strings.Contains(string(got), "7 2 1 1") {
				t.Fatalf("%s vs %s %v", got, want, e)
			}
		})
	}
	for _, bad := range []string{"", "target='unknown'", "target='efm8sb1'\nrun='sh'", "target='efm8bb3'\nstdout='c2d'", "target='classic'\nmax-threads=1", "target='classic'\nincludes=23"} {
		if _, e := loadConfig(".", bad, false); e == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
func TestPublicProjects(t *testing.T) {
	root, err := filepath.Abs("../../benchmarks")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		target, entry, options string
		units                  int
	}{
		{"efm8bb3", "pixels/main.c", "sources=['pixels/main.c','pixels/pixels.c']", 2},
		{"efm8sb1", "pixels/main.c", "sources=['pixels/main.c','pixels/pixels.c']", 2},
		{"efm8bb3", "threads/digits.c", "max-threads=2", 1},
		{"efm8sb1", "threads/digits.c", "max-threads=2", 1},
		{"efm8sb1", "serial/uart.c", "", 1},
		{"efm8lb1", "threads/deep.c", "max-threads=2\nrecursion-stack=256", 1},
		{"efm8ub1", "header/main.c", "sources=['header/main.c','header/other.c']\ndefines=['LOOKUP']", 2},
		{"efm8ub2", "combined/main.c", "sources=['combined/main.c','format/format.c','pixels/pixels.c']\nincludes=['format','pixels']", 3},
		{"classic", "sampling.c", "", 1},
	} {
		t.Run(tc.target+"/"+tc.entry, func(t *testing.T) {
			path := filepath.Join(root, tc.entry)
			text, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			conf := filepath.Join(root, configName)
			cfg := fmt.Sprintf("target=%q\n%s\n", tc.target, tc.options)
			c := &compiler{roots: []string{root}}
			docs := snapshot{conf: buffer(conf, cfg), path: buffer(path, string(text))}
			for uri, ds := range c.check(t.Context(), docs) {
				if len(ds) > 0 {
					t.Fatalf("%s %v", uri, ds)
				}
			}
			if len(c.prior) != tc.units {
				t.Fatalf("got %d units, want %d", len(c.prior), tc.units)
			}
			for key, cached := range c.prior {
				if len(cached.value.syms.byID) == 0 {
					t.Errorf("empty index for %s", key.source)
				}
			}
		})
	}
}
func TestLiveConfiguration(t *testing.T) {
	var docs = snapshot{}
	c := new(compiler)
	for _, part := range []string{"efm8sb1", "efm8bb3"} {
		root := t.TempDir()
		c.roots = append(c.roots, root)
		paths := []string{configName, "main.c", "inc/header.h"}
		texts := []string{"target='" + part + "'\nsources=['main.c']\nincludes=['inc']\n", "#define PREVIOUS 42\n#include <header.h>\nint x=VALUE;\n", "#if !defined(__" + strings.ToUpper(part) + "__) || PREVIOUS != 42\n#error wrong context\n#endif\n#define VALUE 2\n"}
		for j, name := range paths {
			path := filepath.Join(root, name)
			docs[path] = buffer(path, texts[j])
		}
	}
	check := func(want int) {
		t.Helper()
		result := c.check(t.Context(), docs)
		n := 0
		for _, ds := range result {
			n += len(ds)
		}
		if n != want {
			t.Fatalf("got %v want %d", result, want)
		}
	}
	check(0)
	conf := filepath.Join(c.roots[0], configName)
	original := docs[conf]
	docs[conf] = buffer(conf, strings.ReplaceAll(original.Text, "sb1", "bb3"))
	check(1)
	docs[conf] = buffer(conf, "target=123")
	check(1)
	docs[conf] = original
	check(0)
}
func TestMappedDiagnostic(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "hello world.c")
	src := "#define WRAP(x) x\r\n#line 42 \"unrelated.c\"\r\nstruct S {int ok;};\r\nint f(struct S *p){ /*😀*/ return WRAP(p->ok) + WRAP(p->bad); }\r\n"
	doc := buffer(path, src)
	got := new(compiler).check(t.Context(), snapshot{path: doc})[doc.URI]
	start, _ := location(src, strings.Index(src, "bad"))
	if len(got) != 1 || got[0].Range.Start != start || got[0].Range.End.Character != start.Character+3 {
		t.Fatal(got, start)
	}
}

// BenchmarkEditDigits includes all source and header preprocessing, parsing,
// checking and index construction, excluding transport and the debounce timer.
func BenchmarkEditDigits(b *testing.B) {
	root, err := filepath.Abs("../../benchmarks")
	if err != nil {
		b.Fatal(err)
	}
	path := filepath.Join(root, "threads", "digits.c")
	source, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	conf := filepath.Join(root, configName)
	docs := snapshot{conf: buffer(conf, "target='efm8bb3'\nsources=['threads/digits.c']\nmax-threads=2")}
	versions := []document{buffer(path, string(source)), buffer(path, string(source)+"\n")}
	c := compiler{roots: []string{root}}
	version := 0
	for b.Loop() {
		docs[path] = versions[version]
		result := c.check(b.Context(), docs)
		if len(result[docs[path].URI]) != 0 {
			b.Fatal(result)
		}
		version = 1 - version
	}
}

// TestCLIParity compares the installed command's frontend with analysis of the
// same source and project. Each #error is an independent guard against wrong
// values, order, and presence of the driver and user predefines.
func TestCLIParity(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "djnz51.exe")
	if out, err := exec.Command("go", "build", "-o", bin, "../djnz51").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Setenv("DJNZ51_CACHE", "off")
	if err := os.Mkdir(filepath.Join(root, "inc"), 0700); err != nil {
		t.Fatal(err)
	}
	const header = `#if USER != 7 || __DJNZ51_THREADS != 2 || !__DJNZ51_SEMIHOSTING || !__CIP51__ || __STDC_NO_THREADS__
#error wrong build defines
#endif
#ifdef __EFM8BB3__
#if !__DJNZ51_FAR_POINTERS__ || !__EFM8BB31F64G__
#error wrong bb3
#endif
#elif !defined(__EFM8SB10F8G__) || defined(__DJNZ51_FAR_POINTERS__)
#error wrong sb1
#endif
struct Item {int count;};
`
	const source = "#include <values.h>\nint f(struct Item *p) { return p->bogus; }\n"
	file := filepath.Join(root, "demo file.c")
	for path, text := range map[string]string{file: source, filepath.Join(root, "inc", "values.h"): header} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, part := range []string{"efm8bb3", "efm8sb1"} {
		cfg := fmt.Sprintf("target=%q\nsources=['demo file.c']\nincludes=['inc']\ndefines=['USER=7']\nmax-threads=2\nstdout='semihosting'\n", part)
		if err := os.WriteFile(filepath.Join(root, configName), []byte(cfg), 0600); err != nil {
			t.Fatal(err)
		}
		c := compiler{roots: []string{root}}
		issues := c.check(t.Context(), snapshot{file: buffer(file, source)})[fileURI(file)]
		if len(issues) != 1 || issues[0].Message != `unknown field "bogus"` || issues[0].Range.Start != (position{1, 34}) {
			t.Fatal(issues)
		}
		cmd := exec.CommandContext(t.Context(), bin, "-target", part, "-Iinc", "-DUSER=7", "-max-threads", "2", "-semihosting", "-o", "unused.hex", filepath.Base(file))
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err == nil || strings.TrimSpace(string(out)) != file+":2:35: "+issues[0].Message {
			t.Fatalf("CLI mismatch for %s: %s (%v)", part, out, err)
		}
	}
}

func TestConfigurationErrors(t *testing.T) {
	f := newFixture(t)
	uri := f.set(configName, "target='efm8bb3'\r\n incldues=['bad']\r\ncommand='never run this'\r\n")
	ds := f.c.check(t.Context(), f.docs)[uri]
	if len(ds) != 2 || ds[0].Range.Start != (position{1, 1}) || !strings.Contains(ds[0].Message, "incldues") || !strings.Contains(ds[1].Message, "command") {
		t.Fatal(ds)
	}
	for _, bad := range []string{"no-dash=0", "__FILE__", "=1"} {
		f.set(configName, "target='classic'\ndefines=['"+bad+"']")
		ds = f.c.check(t.Context(), f.docs)[uri]
		if len(ds) != 1 || !strings.Contains(ds[0].Message, bad) {
			t.Fatal(ds)
		}
	}
	f.set(configName, "target='classic'\ndefines=['GOOD=7']")
	if ds := f.c.check(t.Context(), f.docs)[uri]; len(ds) != 0 {
		t.Fatal(ds)
	}
}

func TestEndOfFileDiagnostics(t *testing.T) {
	f := newFixture(t)
	for _, source := range []string{
		"int ok;\nvoid f(void) {\n  int n = 1",
		"int ok;\nvoid f(void) {\n  int n = 1;\n",
		"int ok;\r\n#line 40 \"pretend.c\"\r\nint n /*😀*/",
	} {
		uri := f.set("main.c", source)
		ds := f.c.check(t.Context(), f.docs)[uri]
		end, _ := location(source, len(source))
		if len(ds) != 1 || ds[0].Range != (span{end, end}) || !strings.HasPrefix(ds[0].Message, "expected") {
			t.Errorf("want EOF at %v, got %v for %q", end, ds, source)
		}
	}
}
