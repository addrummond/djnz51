package mcs51

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/ir"
)

type firmwareEdit struct{ name, file, from, to string }

var firmwareEdits = []firmwareEdit{
	{"table", "pixels.c", "48, 51, 60, 63", "48, 51, 60, 62"},
	{"lines", "main.c", "request >= 40", "\nrequest >= 40"},
	{"threshold", "main.c", "request >= 40", "request > 40"},
	{"guard", "main.c", "request >= 40", "request >= 40 && request < 100"},
	{"header", "pixels.h", "#define PIXEL_SHIFT_MASK 7", "#define PIXEL_SHIFT_MASK 3"},
}

func firmwareUnits(t testing.TB, e firmwareEdit) []ir.Unit {
	t.Helper()
	root, err := filepath.Abs("../../benchmarks/pixels")
	if err != nil {
		t.Fatal(err)
	}
	overlay := map[string][]byte{}
	if e.file != "" {
		path := filepath.Join(root, e.file)
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Count(src, []byte(e.from)) != 1 {
			t.Fatalf("%s: expected exactly one %q", path, e.from)
		}
		overlay[path] = bytes.Replace(src, []byte(e.from), []byte(e.to), 1)
	}
	var units []ir.Unit
	for _, name := range []string{"main.c", "pixels.c"} {
		path := filepath.Join(root, name)
		src, err := cpp.ProcessOverlay(path, nil, nil, overlay)
		if err != nil {
			t.Fatal(err)
		}
		// A single page bypasses layout search. Model a startup delay
		// long enough to exercise placement across a 2 KiB boundary.
		if name == "main.c" {
			entry := []byte("void main(void) {")
			src = bytes.Replace(src, entry, append(entry, bytes.Repeat([]byte("__djnz51_nop();"), 2048)...), 1)
		}
		units = append(units, ir.Unit{Name: path, Source: src})
	}
	return units
}

// BenchmarkIncremental starts every iteration with the original firmware's
// cache contents and no edited image hit. Keep the developer's cache untouched.
func BenchmarkIncremental(b *testing.B) {
	seed := buildCache{dir: b.TempDir()}
	original := firmwareUnits(b, firmwareEdit{})
	base, err := seed.measure(original, Options{})
	if err != nil {
		b.Fatal(err)
	}
	project, _ := seed.keys(original, Options{})
	var saved savedSearch
	if !seed.read(project, &saved) || len(saved.Layouts) == 0 {
		b.Fatal("expected saved firmware orders")
	}
	keys := map[digest]bool{}
	for _, s := range saved.Layouts {
		keys[s.Key] = true
	}
	for _, e := range firmwareEdits {
		b.Run(e.name, func(b *testing.B) {
			b.ReportAllocs()
			var want Output
			for range b.N {
				b.StopTimer()
				c := buildCache{dir: b.TempDir()}
				entries, err := os.ReadDir(seed.dir)
				if err != nil {
					b.Fatal(err)
				}
				for _, entry := range entries {
					data, err := os.ReadFile(filepath.Join(seed.dir, entry.Name()))
					if err != nil {
						b.Fatal(err)
					}
					if err = os.WriteFile(filepath.Join(c.dir, entry.Name()), data, 0600); err != nil {
						b.Fatal(err)
					}
				}
				if _, err := os.Stat(c.path(project)); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				units := firmwareUnits(b, e)
				memo := new(searchMemo)
				out, err := c.measureWith(units, Options{}, memo)
				b.StopTimer()
				if err != nil {
					b.Fatal(err)
				}
				if e.name == "lines" {
					if !equalImage(base.Image, out.Image) || base.Listing == out.Listing || memo.seeds != nil {
						b.Fatal("expected only listing changes without search")
					}
				} else if equalImage(base.Image, out.Image) {
					b.Fatal("edit did not affect firmware")
				}
				// Check each result against a fresh full search outside the timer.
				if want.Image == nil {
					p, err := ir.ParseUnits(units)
					if err != nil {
						b.Fatal(err)
					}
					want, err = (*searchMemo)(nil).measureHot(p, false)
					if err != nil {
						b.Fatal(err)
					}
				}
				compareArtifacts(b, out, want)
				b.ReportMetric(float64(len(out.Image)), "image-B")
				if memo.seeds == nil {
					if e.name != "table" && e.name != "lines" {
						b.Fatal("unexpected bypass of layout search")
					}
					continue
				}
				var current savedSearch
				if !c.read(project, &current) || len(current.Layouts) == 0 {
					b.Fatal("missing order decisions")
				}
				matches := 0
				for _, s := range current.Layouts {
					if keys[s.Key] {
						matches++
					}
				}
				b.ReportMetric(float64(matches)*100/float64(len(current.Layouts)), "layout-match-%")
			}
		})
	}
}

// BenchmarkFresh measures the same source edits with an empty cache.
func BenchmarkFresh(b *testing.B) {
	for _, e := range firmwareEdits {
		b.Run(e.name, func(b *testing.B) {
			b.ReportAllocs()
			var first Output
			for i := range b.N {
				b.StopTimer()
				c := buildCache{dir: b.TempDir()}
				b.StartTimer()
				out, err := c.measure(firmwareUnits(b, e), Options{})
				b.StopTimer()
				if err != nil {
					b.Fatal(err)
				}
				if i == 0 {
					first = out
				} else {
					compareArtifacts(b, out, first)
				}
				b.ReportMetric(float64(len(out.Image)), "image-B")
			}
		})
	}
}
