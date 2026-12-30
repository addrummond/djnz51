package mcs51

import (
	"fmt"
	"maps"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestIncrementalExclusions(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	// The last edit can reuse the MOV A round across a different register write.
	var last Output
	for step, asm := range []string{"SWAP A", "RL A", "INC A", "MOV A,#5", "MOV A,#6", "MOV R3,#5", "MOV A,#7"} {
		src := fmt.Sprintf(`volatile unsigned char sink;
 void a(void){sink=1;} void b(void){sink=2;}
 void c(void){sink=3;} void d(void){sink=4;}
 void main(void){a();b(); __asm__("%s"); c();d();}`, asm)
		units := []ir.Unit{{Name: "x.c", Source: []byte(src)}}
		stats := NewBuildStats()
		got, err := c.measure(units, Options{Stats: stats})
		if err != nil {
			t.Fatal(err)
		}
		want, err := (buildCache{}).measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, want)
		if step > 0 && maps.Equal(last.Image, got.Image) {
			t.Fatal("edit did not affect linked bytes")
		}
		if skipped := stats.roundSkips.Load(); (skipped > 0) != (step == 1 || step == 2 || step == 4 || step == 6) {
			t.Fatalf("%s skipped %d", asm, skipped)
		}
		last = got
	}
}

func TestNearExclusion(t *testing.T) {
	sizes := []int{99, 102, 102, 100, 0}
	if nearExclusion(sizes, 3, 100) != 1 || nearExclusion(sizes, 3, 99) != 0 || nearExclusion(sizes, 0, 99) != 0 || nearExclusion(sizes, -1, 98) != 0 {
		t.Fatal("expected the first tied exclusion within two bytes of a winning helper")
	}
}

func TestCachedRunnerUp(t *testing.T) {
	parse := func(src string) *ir.Program {
		p, err := ir.Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	large := parse("volatile unsigned char x; void main(void){x=1;x=2;x=3;}")
	small := parse("volatile unsigned char x; void main(void){x=1;}")
	variant := func(name string) (*ir.Program, []int) {
		if name == "" {
			return large, nil
		}
		return small, nil
	}
	names := []string{"", "a", "b", "c"}
	cache := map[digest]int{}
	for step := range 2 {
		m := &searchMemo{stats: NewBuildStats()}
		m.scores.previous = cache
		var runner int
		out, winner := m.searchRound(digest{1}, nil, names, variant, Output{}, false, false, nil, 3, &runner)
		if out.Image == nil || winner != 1 || runner != 2 || m.stats.roundSkips.Load() != int64(step*3) {
			t.Fatalf("step %d winner %d runner %d skips %d", step, winner, runner, m.stats.roundSkips.Load())
		}
		for _, v := range m.scores.save() {
			cache[v.Key] = v.Value
		}
	}
}
