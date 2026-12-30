package mcs51

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

func TestIncrementalEditSequence(t *testing.T) {
	rng := rand.New(rand.NewSource(51023))
	cache := buildCache{dir: t.TempDir()}
	for _, name := range []string{"efm8sb10f8g", "efm8ub2"} {
		dev, err := target.Parse(name)
		if err != nil {
			t.Fatal(err)
		}
		var original string
		for step := range 9 {
			// Move calls through the page boundary, vary a conditional branch
			// around its relative limit, then revisit an earlier image.
			calls := []string{"f();g();", "g();f();", "f();f();", "g();"}[rng.Intn(4)]
			source := fmt.Sprintf(`volatile unsigned char v;
 void f(void){v+=%d;}
 void g(void){v+=7;}
 void main(void){%s
 if(v){%s}
 %s}`, []int{6, 7, 8, 129}[rng.Intn(4)], strings.Repeat("__djnz51_nop();", 1905+rng.Intn(23)), strings.Repeat("__djnz51_nop();", 125+rng.Intn(6)), calls)
			switch step {
			case 0:
				original = source
			case 4:
				source = "\n" + original
			case 8:
				source = original
			}
			units := []ir.Unit{{Name: "edit.c", Source: []byte(source)}}
			opts := Options{Target: dev}
			got, err := cache.measure(units, opts)
			if err != nil {
				t.Fatalf("%s edit %d: %v", name, step, err)
			}
			want, err := (buildCache{}).measure(units, opts)
			if err != nil {
				t.Fatal(err)
			}
			compareArtifacts(t, got, want)
		}
	}
}
