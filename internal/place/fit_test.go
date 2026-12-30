package place

import (
	"math/rand"
	"testing"
)

// Compare against arbitrary byte addresses, independently of left
// justification, object order and the split between views and globals.
func TestFitByteOracle(t *testing.T) {
	rng := rand.New(rand.NewSource(80511))
	for trial := 0; trial < 200; trial++ {
		sizes := [3]int{rng.Intn(4), rng.Intn(4), rng.Intn(5)}
		n := rng.Intn(5) + 2
		var objects []Object
		edges := make([][]bool, n)
		for j := range n {
			x := Object{Name: string(rune('a' + j)), Size: 1 + rng.Intn(3)}
			if rng.Intn(5) == 0 {
				x.Fixed = []Space{DATA, IDATA, XDATA}[rng.Intn(3)]
			}
			objects = append(objects, x)
			edges[j] = make([]bool, n)
			for k := 0; k < j; k++ {
				edges[j][k] = x.Fixed != Unspecified || objects[k].Fixed != Unspecified || rng.Intn(2) == 0
				edges[k][j] = edges[j][k]
			}
		}
		conflict := func(a, b string) bool { return edges[a[0]-'a'][b[0]-'a'] }
		names := []Space{DATA, IDATA, XDATA}
		slots := make([]Location, n)
		fits := func(j int, l Location) bool {
			if objects[j].Fixed != Unspecified && objects[j].Fixed != l.Space {
				return false
			}
			for k, w := range slots[:j] {
				if edges[j][k] && l.Space == w.Space && l.Address < w.Address+objects[k].Size && w.Address < l.Address+objects[j].Size {
					return false
				}
			}
			return true
		}
		var search func(int) bool
		search = func(j int) bool {
			if j == n {
				return true
			}
			for b, limit := range sizes {
				for at := 0; at+objects[j].Size <= limit; at++ {
					slots[j] = Location{names[b], at}
					if fits(j, slots[j]) && search(j+1) {
						return true
					}
				}
			}
			return false
		}
		want := search(0)
		all := append(objects, Object{Name: "reserved", Size: 128 - sizes[1], Fixed: IDATA})
		r, ok := (&FitBudget{Remaining: 1 << 24}).Fit(all, 8+sizes[0], sizes[2], 1, func(string) bool { return true }, conflict)
		if ok != want {
			t.Fatalf("trial %d got %t want %t sizes %v objects %v", trial, ok, want, sizes, objects)
		}
		if !ok {
			continue
		}
		for j, x := range objects {
			slots[j] = r.Locations[x.Name]
			if !fits(j, slots[j]) {
				t.Fatal(trial, slots)
			}
			l := slots[j]
			start := map[Space]int{DATA: 8, IDATA: 128, XDATA: 0}[l.Space]
			end := map[Space]int{DATA: 8 + sizes[0], IDATA: 256, XDATA: sizes[2]}[l.Space]
			block := r.Locations["reserved"]
			if l.Address < start || l.Address+x.Size > end || l.Space == IDATA && l.Address < block.Address+128-sizes[1] && block.Address < l.Address+x.Size {
				t.Fatal(trial, slots)
			}
		}
	}
}

func TestFitBitIsland(t *testing.T) {
	objects := []Object{{Name: "a", Size: 25, Fixed: DATA}, {Name: "b", Size: 13, Fixed: DATA}, {Name: "flag", Bit: true, Size: 1, Fixed: BIT}, {Name: "optional", Bit: true, Size: 1}}
	r, ok := (&FitBudget{Remaining: 1 << 24}).Fit(objects, 47, 0, 1, func(string) bool { return false }, nil)
	if !ok || r.Locations["a"].Address != 8 || r.Locations["b"].Address != 34 || r.Locations["flag"].Address != 8 || r.Locations["optional"] != (Location{BIT, 9}) {
		t.Fatal(r)
	}
	if _, ok := (&FitBudget{Remaining: 1 << 24}).Fit(objects, 46, 0, 1, func(string) bool { return false }, nil); ok {
		t.Fatal("overcommitted DATA")
	}
}

func TestFitExhaustion(t *testing.T) {
	b := FitBudget{Remaining: 1}
	if _, ok := b.Fit([]Object{{Name: "a", Size: 1}}, 128, 0, 1, func(string) bool { return false }, nil); ok || !b.Exhausted {
		t.Fatal("incomplete search reported feasibility")
	}
}
