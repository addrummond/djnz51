package mcs51

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/addrummond/djnz51/internal/place"
)

// Compare the ordering search to an independent byte-by-byte enumeration
// of layouts on small random interference graphs. Each edge has a unique
// program point shared by its two endpoints.
func TestOverlayPackOracle(t *testing.T) {
	rng := rand.New(rand.NewSource(8051))
	for trial := 0; trial < 100; trial++ {
		n := 3 + rng.Intn(4)
		o := overlays{life: map[string]*lifetime{}}
		group := make([]place.Object, n)
		edges := make([][]bool, n)
		total := 0
		for j := range group {
			name := fmt.Sprint(j)
			group[j] = place.Object{Name: name, Size: 1 + rng.Intn(3)}
			total += group[j].Size
			edges[j] = make([]bool, n)
			v := &lifetime{owner: "main", live: make([]bool, n*n)}
			o.life[name] = v
			for k := 0; k < j; k++ {
				if rng.Intn(2) == 0 {
					continue
				}
				edges[j][k] = true
				v.live[j*n+k] = true
				o.life[group[k].Name].live[j*n+k] = true
			}
		}
		optimum := total
		starts := make([]int, n)
		var enumerate func(int, int)
		enumerate = func(j, end int) {
			if j == n {
				optimum = end
				return
			}
			for at := 0; at+group[j].Size < optimum; at++ {
				fits := true
				for k := 0; k < j; k++ {
					if edges[j][k] && at < starts[k]+group[k].Size && starts[k] < at+group[j].Size {
						fits = false
						break
					}
				}
				if fits {
					starts[j] = at
					enumerate(j+1, max(end, at+group[j].Size))
				}
			}
		}
		enumerate(0, 0)
		offsets, size := o.pack(group, total+1)
		if size != optimum {
			t.Fatalf("trial %d got %d want %d", trial, size, optimum)
		}
		for j, x := range group {
			if offsets[j] < 0 || offsets[j]+x.Size > size {
				t.Fatal("outside reservation", trial)
			}
			for k, y := range group[:j] {
				if edges[j][k] && offsets[j] < offsets[k]+y.Size && offsets[k] < offsets[j]+x.Size {
					t.Fatal("overlap", trial, j, k)
				}
			}
		}
	}
}

// At 939 objects the visit budget drops below the length of one order.
func TestOverlayPackBudget(t *testing.T) {
	group := make([]place.Object, 939)
	for i := range group {
		group[i].Size = 1
	}
	o := overlays{life: map[string]*lifetime{"": {owner: "main"}}}
	if pos, size := o.pack(group[:938], 2); len(pos) != 938 || size != 1 {
		t.Fatal(len(pos), size)
	}
	allocs := testing.AllocsPerRun(3, func() {
		if pos, size := o.pack(group, 2); pos != nil || size != 2 {
			t.Fatal(len(pos), size)
		}
	})
	if allocs != 0 {
		t.Fatalf("over-budget search allocated %g times", allocs)
	}
}
