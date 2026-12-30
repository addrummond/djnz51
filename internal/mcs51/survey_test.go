package mcs51

import (
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

func TestStagedSearch(t *testing.T) {
	var src strings.Builder
	src.WriteString("volatile unsigned char sink;")
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&src, "void f%d(void){sink=%d;}", i, i)
	}
	src.WriteString("void main(void){")
	src.WriteString(strings.Repeat("__djnz51_nop();", 2048))
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&src, "f%d();", i)
	}
	src.WriteString("}")
	p, err := ir.Parse([]byte(src.String()))
	if err != nil {
		t.Fatal(err)
	}
	if !stageSearch(p) {
		t.Fatal("expected staged search")
	}
	q, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	dev, _ := target.Parse("efm8sb10f8g")
	m := &searchMemo{target: dev, stats: NewBuildStats(), listing: true}
	got, err := m.measureEvaluated(p, q, false)
	if err != nil || got.finalist != nil || !fitsFlash(got) {
		t.Fatalf("staged result: %v", err)
	}
	broad := &searchMemo{target: dev, listing: true}
	want, err := broad.comparePrograms(p, q, false)
	if err != nil {
		t.Fatal(err)
	}
	want = broad.trySchedule(want, false)
	if !reflect.DeepEqual(got.Image, want.Image) || !reflect.DeepEqual(got.Map, want.Map) {
		t.Fatal("staged image or map differs from full search")
	}
	dev.FlashBytes = 16
	tiny := &searchMemo{target: dev, stats: NewBuildStats(), listing: true}
	overflow, err := tiny.measureEvaluated(p, q, false)
	if err != nil || fitsFlash(overflow) || overflow.Image == nil || tiny.stats.candidates.Load() <= m.stats.candidates.Load() {
		t.Fatalf("missing overflow retry: %v", err)
	}
	p.Funcs[0].Hot = 1
	if stageSearch(p) {
		t.Fatal("speed-directed program staged")
	}
}

func surveyUnits(v int) []ir.Unit {
	var s strings.Builder
	s.WriteString("volatile unsigned char sink;")
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&s, "void f%d(void){sink=%d;}", i, i)
	}
	s.WriteString("void main(void){")
	s.WriteString(strings.Repeat("__djnz51_nop();", 2048))
	fmt.Fprintf(&s, "sink=%d;", v)
	for i := 0; i < 16; i++ {
		fmt.Fprintf(&s, "f%d();", i)
	}
	s.WriteString("}")
	return []ir.Unit{{Name: "main.c", Source: []byte(s.String())}}
}

func TestIncrementalSurvey(t *testing.T) {
	dev, _ := target.Parse("efm8sb10f8g")
	c := buildCache{dir: t.TempDir()}
	for step, v := range []int{19, 20, 129, 0, 19} {
		units := surveyUnits(v)
		stats := NewBuildStats()
		var warm, fresh SourceListing
		got, err := c.measure(units, Options{Target: dev, Stats: stats, Listing: &warm})
		if err != nil {
			t.Fatal(err)
		}
		want, err := (buildCache{dir: t.TempDir()}).measure(units, Options{Target: dev, Listing: &fresh})
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, want)
		if got.probe != nil || !reflect.DeepEqual(warm, fresh) || !reflect.DeepEqual(got.Conventions, want.Conventions) {
			t.Fatalf("step %d: incomplete survey output", step)
		}
		if step == 1 && stats.probes.Load() == 0 {
			t.Fatal("no survey reuse")
		}
	}
}

func TestProbeFlashOrder(t *testing.T) {
	good := Output{probe: &probe{size: 128}}
	bad := Output{probe: &probe{size: 120, overflow: true}}
	if compareImages(good, bad) >= 0 || compareImages(bad, good) <= 0 || candidateLimit(bad, 1, 0) != 0 || candidateLimit(good, 0, 1) != 129 {
		t.Fatal("survey must prefer a fitting image and preserve earlier ties")
	}
	var a Asm
	a.Label("main")
	a.Emit("RET")
	k, _ := a.probeKey(nil, Map{})
	changed, _ := a.probeKey(nil, Map{FixedCode: map[string]ir.CodeRange{"reserved": {Address: 42, Size: 1}}})
	if k == changed {
		t.Fatal("reserved code ranges affect fit")
	}
}

func TestIncrementalSurveyHistories(t *testing.T) {
	dev, _ := target.Parse("efm8sb10f8g")
	// Keep a conditional transfer near the relative range and a call
	// near a page boundary while changing the live helper set.
	source := func(n int) []ir.Unit {
		var b strings.Builder
		b.WriteString("volatile unsigned char sink, sample;")
		for j := 0; j < 17; j++ {
			fmt.Fprintf(&b, "void f%d(void){sink=sample+%d;}", j, j+1)
		}
		fmt.Fprintf(&b, "unsigned char data[%d];void main(void){", 8+n%5)
		fmt.Fprintf(&b, "data[sample&7]=%d; if(sample){%s}", n, strings.Repeat("__djnz51_nop();", 124+n%8))
		b.WriteString(strings.Repeat("__djnz51_nop();", 1850))
		for j := 0; j < 16+n%2; j++ {
			fmt.Fprintf(&b, "f%d();", j)
		}
		b.WriteString("sink=data[sample&7];}")
		return []ir.Unit{{Name: "edit.c", Source: []byte(b.String())}}
	}
	rng := rand.New(rand.NewSource(603))
	paths := [][]int{{1, 2, 1, 3}, {7, 6, 3}}
	for range 5 {
		paths[1] = append(paths[1], rng.Intn(254)+1)
	}
	for _, path := range paths {
		c := buildCache{dir: t.TempDir()}
		for _, n := range path {
			units := source(n)
			got, err := c.measure(units, Options{Target: dev})
			if err != nil {
				t.Fatalf("edit %d: %v", n, err)
			}
			want, err := (buildCache{dir: t.TempDir()}).measure(units, Options{Target: dev})
			if err != nil {
				t.Fatal(err)
			}
			compareArtifacts(t, got, want)
		}
	}
}

func TestIncrementalSurveyOverflow(t *testing.T) {
	dev, _ := target.Parse("efm8sb10f8g")
	dev.FlashBytes = 100
	c := buildCache{dir: t.TempDir()}
	for _, v := range []int{42, 43} {
		units := surveyUnits(v)
		stats := NewBuildStats()
		got, err := c.measure(units, Options{Target: dev, Stats: stats})
		if err != nil {
			t.Fatal(err)
		}
		want, err := (buildCache{}).measure(units, Options{Target: dev})
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, want)
		if got.CheckFlash() == nil || v == 43 && stats.probes.Load() == 0 {
			t.Fatal("missing overflow rejection or probe reuse")
		}
	}
}

func TestSurveyAlternate(t *testing.T) {
	candidate := func(size int) Output { return Output{finalist: &finalist{}, probe: &probe{size: size}} }
	best := candidate(7000)
	best.considerAlternate(best)
	best.considerAlternate(candidate(7033))
	overflow := candidate(7001)
	overflow.probe.overflow = true
	best.considerAlternate(overflow)
	if best.finalist.alternate != nil {
		t.Fatal("duplicate, distant or overflowing challenger")
	}
	best.considerAlternate(candidate(7032))
	first := candidate(7013)
	best.considerAlternate(first)
	best.considerAlternate(candidate(7013))
	if got := best.finalist.alternate; got == nil || got.finalist != first.finalist {
		t.Fatal("expected first of two tied challengers")
	}
}
