package parse_test

import (
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/parse"
	"github.com/addrummond/djnz51/internal/testcases"
)

// Exercise the public, strict parser without a symbol table or a compiler.
func TestStandaloneCorpus(t *testing.T) {
	count := 0
	check := func(name, src string) {
		u, err := parse.Parse(src, name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			return
		}
		if len(u.Declarations) == 0 {
			t.Errorf("%s: empty unit", name)
		}
		count++
	}
	for _, fixture := range append(testcases.ByteComparisons(), testcases.RunningTotal(), testcases.OffsetSample()) {
		check(fixture.Name, fixture.Source)
	}
	root := "../../benchmarks"
	dirs := []string{filepath.Join(root, "format"), filepath.Join(root, "pixels")}
	for _, pattern := range []string{"*.c", "*/*.c"} {
		paths, err := filepath.Glob(filepath.Join(root, pattern))
		if err != nil || len(paths) == 0 {
			t.Fatal(pattern, err)
		}
		for _, path := range paths {
			defines := []string{"__EFM8SB1__=1"}
			switch filepath.Base(filepath.Dir(path)) {
			case "slstk2022a":
				defines = []string{"__EFM8BB3__=1"}
			case "threads":
				switch filepath.Base(path) {
				case "bb3.c", "bb3_rate.c":
					defines = []string{"__EFM8BB3__=1"}
				case "deep.c", "pingpong.c", "producer.c", "token.c":
					defines = []string{"__EFM8LB1__=1"}
				}
				defines = append(defines, "__DJNZ51_THREADS=2")
			}
			data, err := cpp.Process(path, dirs, defines)
			if err != nil {
				t.Errorf("%s: %v", path, err)
				continue
			}
			check(path, string(data))
		}
	}
	t.Logf("parsed %d translation units", count)
}
