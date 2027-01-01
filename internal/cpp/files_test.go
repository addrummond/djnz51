package cpp

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParallelFiles(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "123456")
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "shared.h"), "#if 0\nunused\n#endif\n#define SAME 42\n")
	var paths []string
	for i := range 9 {
		path := filepath.Join(dir, fmt.Sprintf("%d.c", i))
		paths = append(paths, path)
		writeFile(t, path, fmt.Sprintf(`#include "shared.h"
#warning message %d
#define VALUE%d 3
#line 10 "common.c"
int x = VALUE%d + SAME;
const char *t=__TIME__;
`, i, i, i))
	}
	var expected Sources
	skipped := map[string][]int{}
	var log bytes.Buffer
	var want [][]byte
	for _, path := range paths {
		b, err := processUnit(path, nil, nil, nil, &expected, skipped, time.Now(), &log, nil)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, b)
	}
	for _, n := range []int{1, 2, 8} {
		var got Sources
		lines := map[string][]int{}
		var warnings bytes.Buffer
		data, err := processFiles(paths, nil, nil, &got, lines, &warnings, n)
		if err != nil || !reflect.DeepEqual(data, want) || !reflect.DeepEqual(got, expected) || !reflect.DeepEqual(skipped, lines) || warnings.String() != log.String() {
			t.Fatalf("%d workers differ from sequential preprocessing: %v", n, err)
		}
	}
	var warnings bytes.Buffer
	_, err := processFiles([]string{paths[0], filepath.Join(dir, "bad.c"), paths[1]}, nil, nil, nil, nil, &warnings, 3)
	if err == nil || !strings.Contains(warnings.String(), "message 0") || strings.Contains(warnings.String(), "message 1") {
		t.Fatal(err, warnings.String())
	}
}

func TestHeaderPathSearch(t *testing.T) {
	dir := t.TempDir()
	first, last := filepath.Join(dir, "first"), filepath.Join(dir, "last")
	writeFile(t, filepath.Join(last, "config.h"), "fallback\n")
	var paths []string
	for _, name := range []string{"one", "two"} {
		path := filepath.Join(dir, name, "unit.c")
		paths = append(paths, path)
		writeFile(t, filepath.Join(dir, name, "config.h"), "local_"+name+"\n")
		writeFile(t, path, `#include "config.h"
#if __has_include(<config.h>)
#include <config.h>
#endif
`)
	}
	check := func(want string) {
		t.Helper()
		for _, workers := range []int{1, 2} {
			out, err := processFiles(paths, []string{first, last}, nil, nil, nil, new(bytes.Buffer), workers)
			if err != nil {
				t.Fatal(err)
			}
			for i, name := range []string{"one", "two"} {
				var got []string
				for line := range strings.Lines(string(out[i])) {
					if !strings.HasPrefix(line, "#line ") {
						got = append(got, strings.Fields(line)...)
					}
				}
				if !reflect.DeepEqual(got, []string{"local_" + name, want}) {
					t.Fatalf("%s with %d workers: %q", name, workers, got)
				}
			}
		}
	}
	check("fallback")
	writeFile(t, filepath.Join(first, "config.h"), "override\n")
	check("override")
}

func TestSharedDefinitions(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "nested.h"), `#line 71 "nested.c"
#define VALUE(x) ((x)+OFFSET)
#define WHERE __FILE__
const char *inner = WHERE;
int position = __LINE__;
`)
	writeFile(t, filepath.Join(dir, "shared.h"), `#line 37 "header.c"
#include "nested.h"
const char *middle = WHERE;
int restored = __LINE__;
`)
	var paths []string
	for i := range 12 {
		path := filepath.Join(dir, fmt.Sprintf("%d.c", i))
		paths = append(paths, path)
		writeFile(t, path, fmt.Sprintf(`#define OFFSET %d
#line 14 "unit%d.c"
#include "shared.h"
const char *outer = WHERE;
int n = VALUE(__LINE__);
#undef VALUE
#define VALUE 99
`, i, i))
	}
	for _, workers := range []int{1, 2, 8} {
		data, err := processFiles(paths, nil, nil, nil, nil, &bytes.Buffer{}, workers)
		if err != nil {
			t.Fatal(err)
		}
		for i, src := range data {
			for _, want := range []string{`inner = "nested.c"`, "position = 74", `middle = "header.c"`, "restored = 39", fmt.Sprintf(`outer = "unit%d.c"`, i), fmt.Sprintf("n = ((16)+%d)", i)} {
				if !bytes.Contains(src, []byte(want)) {
					t.Fatalf("missing %q with %d workers in %s", want, workers, src)
				}
			}
		}
	}
	bad := filepath.Join(dir, "bad.c")
	writeFile(t, bad, "#define VALUE 123\n#include \"nested.h\"\n")
	if _, err := processFiles([]string{paths[0], bad}, nil, nil, nil, nil, &bytes.Buffer{}, 1); err == nil || !strings.Contains(err.Error(), "incompatible redefinition of VALUE") {
		t.Fatalf("missing redefinition error: %v", err)
	}
}

func BenchmarkSharedHeaders(b *testing.B) {
	dir := b.TempDir()
	var h strings.Builder
	for i := range 1024 {
		fmt.Fprintf(&h, "#define CONST_%d %dU\n", i, i)
	}
	if err := os.WriteFile(filepath.Join(dir, "shared.h"), []byte(h.String()), 0600); err != nil {
		b.Fatal(err)
	}
	var paths []string
	for i := range 16 {
		path := filepath.Join(dir, fmt.Sprintf("%d.c", i))
		if err := os.WriteFile(path, []byte("#include \"shared.h\"\nint x = CONST_42;\n"), 0600); err != nil {
			b.Fatal(err)
		}
		paths = append(paths, path)
	}
	b.ReportAllocs()
	for b.Loop() {
		data, err := ProcessFiles(paths, nil, nil, nil, nil)
		if err != nil || !bytes.Contains(data[0], []byte("42U")) {
			b.Fatalf("expansion failed: %v", err)
		}
	}
}
