package mcs51

import (
	"reflect"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/ir"
)

func TestSourceLineCache(t *testing.T) {
	// The same input line moves to two different output lines. The
	// helper is in another unit, with its own independent line numbers.
	for _, trial := range []bool{false, true} {
		c := buildCache{dir: t.TempDir()}
		opts := Options{Trial: trial}
		var base Output
		for i, sep := range []string{" ", "\n", "\n\n"} {
			units := []ir.Unit{
				{Name: "main.c", Source: []byte("volatile unsigned char v; void f(void); void main(void){v=10;" + sep + "f();v=20;}")},
				{Name: "other.c", Source: []byte(strings.Repeat("\n", i) + "extern volatile unsigned char v; void f(void){v=1;" + sep + "v=2;}")},
			}
			m := new(searchMemo)
			got, err := c.measureWith(units, opts, m)
			if err != nil {
				t.Fatal(err)
			}
			p, err := ir.ParseUnits(units)
			if err != nil {
				t.Fatal(err)
			}
			want, err := (*searchMemo)(nil).measureHot(p, trial)
			if err != nil {
				t.Fatal(err)
			}
			compareArtifacts(t, got, want)
			if i > 0 && (m.seeds != nil || !equalImage(base.Image, got.Image) || got.Listing == base.Listing) {
				t.Fatalf("edit %d did not reuse code and update listing", i)
			}
			base = got
		}
	}
}

func TestSourceLineCacheRejectsBadRows(t *testing.T) {
	for _, ids := range [][]int{{0}, {0, 1, 2}, {0, -1}, {0, 3}} {
		out := Output{Listing: "0000  00  L0  NOP\n0001  22  L2  RET\n"}
		s := linkedTemplate{Rows: ids}
		if s.resolve(&out, []int{0, 12, 15}) {
			t.Errorf("accepted %v", ids)
		}
	}
}

func TestListingOrigins(t *testing.T) {
	for _, dir := range []string{"", t.TempDir()} {
		c := buildCache{dir: dir}
		for _, pad := range []string{"", "", "\n"} {
			units := []ir.Unit{
				{Name: "main.c", Source: []byte("volatile unsigned char v; void f(void); void main(void){f();v++;}")},
				{Name: "other.c", Source: []byte(pad + "extern volatile unsigned char v; void f(void){v=1;}")},
			}
			plain, err := c.measure(units, Options{})
			if err != nil {
				t.Fatal(err)
			}
			src := new(SourceListing)
			pretty, err := c.measure(units, Options{Listing: src})
			if err != nil {
				t.Fatal(err)
			}
			compareArtifacts(t, plain, pretty)
			if len(src.Rows) != strings.Count(pretty.Listing, "\n") {
				t.Fatal(src.Rows)
			}
			found := false
			for _, r := range src.Rows {
				if r.Function == "f" && r.File == "other.c" && r.Line == len(pad)+1 {
					found = true
				}
			}
			if !found {
				t.Fatal(src.Rows)
			}
		}
	}
}

func TestSharedSourceLines(t *testing.T) {
	a := Asm{multi: true}
	a.Label("main")
	for j := range 3 {
		a.Line(2*j + 1)
		a.Emit("XRLI", 0x5a)
		a.Emit("ADDI", 0x0c)
		a.Line(2*j + 2)
		a.Emit("MOVDA", 0x23)
		a.Emit("XRL", 0x21)
	}
	a.Emit("RET")
	a.Label("@end.main")
	outline(&a, map[string]bool{"main": true})
	_, _, lst, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	out := Output{Listing: lst}
	var src linkedTemplate
	for _, shift := range []int{0, 100} {
		p := &ir.Program{Funcs: []ir.Func{{Name: "main", File: "f.c"}}}
		for i := range 6 {
			p.Funcs[0].Code = append(p.Funcs[0].Code, ir.Inst{Line: shift + i + 1})
		}
		_, lines := sourceRefs(p)
		if !src.resolve(&out, lines) {
			t.Fatal(lst)
		}
		var listing SourceListing
		listing.record(p, &src, nil)
		if len(listing.Shared) != 4 {
			t.Fatal(lst, listing.Shared)
		}
		for row, others := range listing.Shared {
			seen := map[int]bool{}
			for _, l := range append(others, listing.Rows[row]) {
				seen[l.Line-shift] = true
			}
			if len(seen) != 3 || !(seen[1] && seen[3] && seen[5] || seen[2] && seen[4] && seen[6]) {
				t.Fatal(lst, seen)
			}
		}
	}
}

func TestLoopSourceCache(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	for pad := 0; pad < 3; pad++ {
		code := strings.Repeat("\n", pad) + `volatile unsigned char a[32];
int main(void){
 for(int i=0;i<16;i++){
  if(i<20)
   a[2*i+1]=7*i+3;
 }
 return 0;
}`
		units := []ir.Unit{{Name: "main.c", Source: []byte(code)}}
		src := new(SourceListing)
		memo := new(searchMemo)
		_, err := c.measureWith(units, Options{Listing: src}, memo)
		if err != nil {
			t.Fatal(err)
		}
		if pad > 0 && memo.seeds != nil {
			t.Fatal("expected linked image reuse")
		}
		if len(src.RemovedTests) != 1 || src.References[src.RemovedTests[0].Ref].Line != 4+pad {
			t.Fatal(src.RemovedTests, src.References)
		}
		found := false
		for _, m := range src.Optimizations {
			if m.Kind == "decrement" && m.Symbol == "i" && src.References[m.Header].Line == 3+pad {
				found = true
			}
		}
		if !found {
			t.Fatal(src.Optimizations, src.References)
		}
	}
}

func TestExactListingCache(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	units := []ir.Unit{{Name: "example.c", Source: []byte(`volatile unsigned char a[32];
int main(void){
 for(int i=0;i<16;i++){
  if(i<20) a[2*i+1]=7*i+3;
 }
 return 0;
}`)}}
	var first SourceListing
	cold, err := c.measure(units, Options{Listing: &first})
	if err != nil {
		t.Fatal(err)
	}
	// Current buffers can change even if comments disappear in preprocessing.
	current := &cpp.Sources{Files: map[string][]string{"example.c": {"// current"}}}
	second := SourceListing{Sources: current}
	stats := NewBuildStats()
	warm, err := c.measure(units, Options{Listing: &second, Stats: stats})
	if err != nil {
		t.Fatal(err)
	}
	compareArtifacts(t, cold, warm)
	if stats.parse.calls.Load() != 0 || stats.writtenBytes.Load() != 0 || second.Sources != current {
		t.Fatal("exact listing hit should use current buffers without parsing or writing")
	}
	second.Sources = nil
	if !reflect.DeepEqual(first, second) {
		t.Fatal("annotations changed across exact rebuild")
	}
	for i, x := range first.Optimizations {
		for j, y := range first.Optimizations {
			if (x == y) != (second.Optimizations[i] == second.Optimizations[j]) {
				t.Fatal("lost shared annotation identity")
			}
		}
	}
}

func TestIndexedSourceMerge(t *testing.T) {
	var seen sourceSet
	for range 2 {
		n := node{line: 7, mark: 2, also: &sourceID{63, &sourceID{1 << 30, nil}}}
		initial := n.also
		seen.reset(initial)
		n.mergeIndexed(node{line: 63, mark: 2, also: &sourceID{64, &sourceID{7, nil}}}, &seen)
		if n.mark != 2 {
			t.Fatal("lost shared optimization")
		}
		for _, id := range []int{0, 1 << 30, 64, 65535, 65536, 65535, 65536, 7, 65} {
			n.mergeIndexed(node{line: id}, &seen)
		}
		var got []int
		for x := n.also; x != nil; x = x.next {
			got = append(got, x.line)
		}
		if want := []int{65, 65536, 65535, 64, 63, 1 << 30}; !reflect.DeepEqual(got, want) || n.line != 7 || n.mark != 0 || n.also.next.next.next.next != initial {
			t.Fatalf("incorrect source merge: %d, %v", n.line, got)
		}
	}
}

func BenchmarkMergeSources(b *testing.B) {
	for _, indexed := range []bool{false, true} {
		name := "scan"
		if indexed {
			name = "indexed"
		}
		b.Run(name, func(b *testing.B) {
			var seen *sourceSet
			if indexed {
				seen = new(sourceSet)
			}
			b.ReportAllocs()
			for b.Loop() {
				var n node
				if seen != nil {
					seen.reset(nil)
				}
				for i := range 1024 {
					n.mergeIndexed(node{line: i + 1}, seen)
				}
			}
		})
	}
}
