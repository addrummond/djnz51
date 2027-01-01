package mcs51

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func compareArtifacts(t testing.TB, got, want Output) {
	t.Helper()
	gh, err := got.Image.Encode()
	if err != nil {
		t.Fatal(err)
	}
	wh, err := want.Image.Encode()
	if err != nil {
		t.Fatal(err)
	}
	gm, err := json.MarshalIndent(got.Map, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	wm, err := json.MarshalIndent(want.Map, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gh, wh) || !bytes.Equal(gm, wm) || got.Listing != want.Listing {
		t.Fatalf("cache changed outputs (HEX equal %v, map equal %v, listing equal %v)", bytes.Equal(gh, wh), bytes.Equal(gm, wm), got.Listing == want.Listing)
	}
}

func TestCacheInputs(t *testing.T) {
	dir := t.TempDir()
	put := func(name, src string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	c := buildCache{dir: t.TempDir()}
	main := put("main.c", `unsigned char mix(unsigned char); volatile unsigned char result;
 void timer(void){result++;}
 void main(void){result=mix(7);}`)
	const helper = "#include \"inc.h\"\nunsigned char mix(unsigned char x){return x + STEP + BIAS;}\n"
	lib := put("lib.c", helper)
	paths := []string{main, lib}
	var opts Options
	var last digest
	run := func(bias string) {
		t.Helper()
		units, err := preprocess(paths, nil, []string{"BIAS=" + bias}, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, k := c.keys(units, opts)
		if last == k {
			t.Fatal("key did not change")
		}
		last = k
		p, err := ir.ParseUnitsWithInterrupts(units, opts.Interrupts)
		if err != nil {
			t.Fatal(err)
		}
		want, err := (*searchMemo)(nil).measureHot(p, opts.Trial)
		if err != nil {
			t.Fatal(err)
		}
		cold, err := c.measure(units, opts)
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, cold, want)
		// A hit must leave the existing publication in place.
		epoch := time.Unix(1000000000, 0)
		if err := os.Chtimes(c.path(k), epoch, epoch); err != nil {
			t.Fatal(err)
		}
		warm, err := c.measure(units, opts)
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, warm, want)
		if cold.imageEnd != 0 || warm.imageEnd != 0 || want.imageEnd != 0 {
			t.Fatal("final output retained a trial's flash bound")
		}
		if info, e := os.Stat(c.path(k)); e != nil || !info.ModTime().Equal(epoch) {
			t.Fatal("warm build republished entry", e)
		}
	}
	put("inc.h", "#define STEP 10\n")
	run("2")
	put("inc.h", "#define STEP 11\n")
	run("2")
	run("3")
	put("lib.c", "\n"+helper)
	run("3")
	put("lib.c", "[[djnz51::hot]] unsigned char mix(unsigned char);\n"+helper)
	run("3")
	opts.Interrupts = map[int]string{1: "timer"}
	run("3")
	opts.Interrupts = map[int]string{0: "timer"}
	run("3")
	opts.Trial = true
	run("3")
	slices.Reverse(paths)
	run("3")
	c.compiler[0]++
	run("3")
	put("inc.h", "#error bad header\n")
	if _, err := preprocess(paths, nil, nil, nil); err == nil {
		t.Fatal("accepted invalid header")
	}
}

func TestCacheRecovery(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	units := []ir.Unit{{Name: "test.c", Source: []byte("void main(void){}")}}
	opts := Options{}
	_, k := c.keys(units, opts)
	want, err := c.measure(units, opts)
	if err != nil {
		t.Fatal(err)
	}
	path := c.path(k)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)-1] ^= 1
	for _, broken := range [][]byte{b, b[:3]} {
		if err := os.WriteFile(path, broken, 0600); err != nil {
			t.Fatal(err)
		}
		if c.read(k, &Output{}) {
			t.Fatal("accepted damaged entry")
		}
		got, err := c.measure(units, opts)
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, want)
		if !c.read(k, &Output{}) {
			t.Fatal("entry not repaired")
		}
	}
	c.dir = path // A file in place of the cache directory.
	got, err := c.measure(units, opts)
	if err != nil {
		t.Fatal(err)
	}
	compareArtifacts(t, got, want)
}

func TestCacheConcurrent(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	units := []ir.Unit{{Source: []byte("volatile unsigned char x; void f(void){++x;} void main(void){f();}")}}
	want, err := Compile(units[0].Source, false)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := c.measure(units, Options{})
			if err != nil {
				t.Error(err)
				return
			}
			compareArtifacts(t, got, want)
		}()
	}
	wg.Wait()
	files, err := os.ReadDir(c.dir)
	// The image, linked template and project summaries are separate
	// publications, even for programs small enough to skip page layout.
	if err != nil || len(files) != 3 {
		t.Fatal(files, err)
	}
	project, _ := c.keys(units, Options{})
	var saved savedSearch
	if !c.read(project, &saved) || len(saved.Facts) == 0 {
		t.Fatal("missing function bounds")
	}
}

func TestCacheEviction(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	path := filepath.Join(c.dir, "keep")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for i := range 259 {
		c.write(digest{byte(i), byte(i >> 8)}, i)
	}
	c.trim()
	files, err := os.ReadDir(c.dir)
	if err != nil || len(files) != 257 {
		t.Fatal(len(files), err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestSelectionMemo(t *testing.T) {
	p, err := ir.Parse([]byte("unsigned int word; unsigned char x; void main(void){x=word>>3;}"))
	if err != nil {
		t.Fatal(err)
	}
	m := new(searchMemo)
	f := p.Funcs[0]
	loc := map[string]place.Location{"x": {Space: place.DATA, Address: 16}, "word": {Space: place.DATA, Address: 8}}
	vol := map[string]bool{}
	for i := range 5 {
		switch i {
		case 1:
			vol["word"] = true
		case 2:
			loc["word"] = place.Location{Space: place.IDATA, Address: 128}
		case 3:
			f.Code = slices.Clone(f.Code)
			f.Code[1].Value = 2
		}
		if i == 4 {
			f.Code[2].FastShift = true
		}
		for range 2 {
			m.selection(f, loc, vol)
		}
		count := 0
		m.plans.Range(func(k, v any) bool { count++; return true })
		if count != i+1 {
			t.Fatalf("step %d: %d plans", i, count)
		}
	}
}

// Preserve the call graph across a callee edit, then move a page boundary.
// Both edits must rerun the full search and emit the current instructions.
func TestIncrementalPageOrder(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	const driver = `unsigned char pad(void); unsigned char read(void);
 volatile unsigned char sink;
 void main(void){sink=read();sink=pad();sink=read();}`
	var before Output
	var previous []savedLayout
	for i, tc := range []struct{ n, value int }{{2048, 23}, {2048, 24}, {2080, 24}} {
		src := fmt.Sprintf("unsigned char pad(void){%sreturn 7;} unsigned char read(void){return %d;}", strings.Repeat("__djnz51_nop();", tc.n), tc.value)
		units := []ir.Unit{{Name: "driver.c", Source: []byte(driver)}, {Name: "lib.c", Source: []byte(src)}}
		p, err := ir.ParseUnits(units)
		if err != nil {
			t.Fatal(err)
		}
		want, err := (*searchMemo)(nil).measureHot(p, false)
		if err != nil {
			t.Fatal(err)
		}
		got, err := c.measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, want)
		if equalImage(got.Image, before.Image) {
			t.Fatal("edit did not change image")
		}
		before = got
		project, _ := c.keys(units, Options{})
		var saved savedSearch
		if !c.read(project, &saved) || len(saved.Layouts) == 0 {
			t.Fatal("no saved orders")
		}
		shared := false
		for _, a := range previous {
			for _, b := range saved.Layouts {
				if a.Key == b.Key {
					shared = true
				}
			}
		}
		if (i == 1) != shared {
			t.Fatalf("edit %d: shared order keys %v", i, shared)
		}
		previous = saved.Layouts
	}
}

func TestSelectionMemoBindings(t *testing.T) {
	p, err := ir.Parse([]byte("unsigned char x,y;void main(void){y=x;}"))
	if err != nil {
		t.Fatal(err)
	}
	m := new(searchMemo)
	bind := func(from, to int) plan {
		return m.selection(p.Funcs[0], map[string]place.Location{"x": {Space: place.SFR, Address: from}, "y": {Space: place.DATA, Address: to}}, nil)
	}
	a, b, c := bind(0x90, 10), bind(0x90, 15), bind(0x91, 15)
	if a.frames != b.frames || b.frames == c.frames {
		t.Fatal("wrong dependencies for DATA or SFR address")
	}
	var code Asm
	b.at[0].emit(&code, map[string]int{"y": 15}, nil)
	c.at[0].emit(&code, map[string]int{"y": 15}, nil)
	if !slices.Equal(code.nodes[0].args, []int{15, 0x90}) || !slices.Equal(code.nodes[1].args, []int{15, 0x91}) {
		t.Fatal(code.nodes)
	}
}

func TestOverflowSourceReference(t *testing.T) {
	src := "void main(void) {\n" + strings.Repeat("\n", 29) +
		strings.Repeat(`__asm__ volatile("`+strings.Repeat(`NOP\n`, 4096)+`");`, 16) + "}"
	units := []ir.Unit{{Name: "overflow.c", Source: []byte(src)}}
	for _, dir := range []string{"", t.TempDir()} {
		stats := NewBuildStats()
		_, err := (buildCache{dir: dir}).measure(units, Options{Stats: stats, Listing: new(SourceListing)})
		if err == nil || err.Error() != "line 31: code exceeds 8051 address space" {
			t.Fatalf("got %v", err)
		}
		if n := stats.search.calls.Load(); n != 1 {
			t.Fatalf("overflow took %d searches", n)
		}
	}
}

func TestMetadataCache(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	var base Output
	for j, v := range []int{4, 4, 8, 8, 4} {
		src := fmt.Sprintf("void main(void){%s__djnz51_metadata(\"test\",0,1,\"x\",%d);}", strings.Repeat("\n", j), v)
		units := []ir.Unit{{Name: "a.c", Source: []byte(src)}}
		for _, listing := range []*SourceListing{{}, nil, {}} {
			out, err := c.measure(units, Options{Listing: listing})
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Map.Metadata) != 1 {
				t.Fatal(out.Map.Metadata)
			}
			m := out.Map.Metadata[0]
			if m.Value != fmt.Sprint(v) || len(m.Sources) != 1 || m.Sources[0].Line != j+1 {
				t.Fatal(m)
			}
			if base.Image == nil {
				base = out
			}
			if !maps.Equal(base.Image, out.Image) {
				t.Fatal("metadata-only edit changed image")
			}
		}
	}
}

func TestCacheSelectionWindows(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	for j, src := range []string{
		"volatile unsigned char sink;unsigned char a,b;void copy(){b=a;sink=b;}void main(){a=3;copy();}",
		"volatile unsigned char sink;unsigned char a,b;void copy(){b=a;sink=b;}void main(){a=13;copy();}",
		"volatile unsigned char sink,a;unsigned char b;void copy(){b=a;sink=b;}void main(){a=13;copy();}",
	} {
		units := []ir.Unit{{Name: "copy.c", Source: []byte(src)}}
		stats := NewBuildStats()
		got, err := c.measure(units, Options{Stats: stats})
		if err != nil {
			t.Fatal(err)
		}
		fresh, err := (buildCache{}).measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, fresh)
		if j == 1 && stats.selectionReuse.previous.Load() == 0 {
			t.Fatal("no replay in unchanged function")
		}
	}
}

func TestCacheSelectionAcrossEarlierEdit(t *testing.T) {
	cache := buildCache{dir: t.TempDir()}
	for _, extra := range []string{"", "sink++;\n"} {
		src := "volatile unsigned char sink;\nvoid first(void){" + extra + "sink=42;}\n" +
			"void second(void){ sink++; }\nvoid main(void){ first(); second(); second(); }"
		units := []ir.Unit{{Name: "shift.c", Source: []byte(src)}}
		stats := NewBuildStats()
		got, err := cache.measure(units, Options{Stats: stats})
		if err != nil {
			t.Fatal(err)
		}
		fresh, err := (buildCache{}).measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, fresh)
		if extra != "" && stats.selectionReuse.previous.Load() == 0 {
			t.Fatal("earlier edit invalidated later function")
		}
	}
}

func TestInlineSeedCacheKeys(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	units := []ir.Unit{{Name: "main.c", Source: []byte("volatile unsigned char x;void main(void){x++;}")}}
	for _, tc := range []struct {
		seed *uint64
		want uint64
		hit  bool
	}{
		{nil, 1, false}, {new(uint64(0)), 0, false}, {new(uint64(1)), 1, true},
		{new(^uint64(0)), ^uint64(0), false}, {new(uint64(0)), 0, true},
	} {
		stats := NewBuildStats()
		got, err := c.measure(units, Options{InlineSeed: tc.seed, Stats: stats})
		if err != nil {
			t.Fatal(err)
		}
		if got.Map.InlineSeed != tc.want || (stats.parse.calls.Load() == 0) != tc.hit || (!tc.hit && stats.candidates.Load() == 0) {
			t.Fatalf("seed %d hit %t: map seed %d, parses %d, candidates %d", tc.want, tc.hit, got.Map.InlineSeed, stats.parse.calls.Load(), stats.candidates.Load())
		}
	}
}
