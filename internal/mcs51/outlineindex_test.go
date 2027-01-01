package mcs51

import (
	"math/rand"
	"testing"
)

func TestOutlineMinimum(t *testing.T) {
	var scratch outlineScratch
	var lengths []int
	for sites := 1; sites <= 9; sites++ {
		lengths = append(lengths, 4)
		data := make([]byte, sites*4)
		scratch.prefixes.build(data, lengths)
		for _, call := range []int{2, 3} {
			size := 4
			for size <= outlineLimit && sites*size <= sites*call+size+1 {
				size++
			}
			if got := scratch.prefixes.minimum(data, call); got != size {
				t.Fatalf("%d sites, %d-byte call: got %d, want %d", sites, call, got, size)
			}
		}
		scratch.release()
	}
}

// Compare the filter to a byte-at-a-time search at every distinct
// instruction boundary, including those adjacent to barriers and labels.
func TestDisjointOutlinePrefixes(t *testing.T) {
	r := rand.New(rand.NewSource(8051))
	var scratch outlineScratch
	for trial := range 200 {
		var data []byte
		var lengths, starts []int
		for range 96 {
			n := r.Intn(5) - 1
			lengths = append(lengths, n)
			if n <= 0 {
				continue
			}
			starts = append(starts, len(data))
			for range n {
				data = append(data, byte(r.Intn(1+trial%5)))
			}
		}
		scratch.prefixes.build(data, lengths)
		for _, i := range starts {
			if i+4 > len(data) {
				break
			}
			got := scratch.prefixes.limit(data, i)
			for _, j := range starts {
				n := 0
				for n < 48 && n < max(i, j)-min(i, j) && max(i, j)+n < len(data) && data[i+n] == data[j+n] {
					n++
				}
				if n >= 4 && got < n {
					t.Fatalf("trial %d at %d and %d: lost %d-byte match, bound %d", trial, i, j, n, got)
				}
			}
		}
		scratch.release()
	}
}

func TestOutlinePrefixBoundaries(t *testing.T) {
	var scratch outlineScratch
	for _, size := range []int{65536, 65537, 64} {
		data := make([]byte, size)
		copy(data, "123456789abcdef")
		copy(data[size-15:], "123456789abcdef")
		lengths := make([]int, size)
		for i := range lengths {
			lengths[i] = 1
		}
		scratch.prefixes.build(data, lengths)
		for _, site := range []int{0, size - 15} {
			if bound := scratch.prefixes.limit(data, site); bound < 15 {
				t.Fatalf("length %d, site %d: bound %d", size, site, bound)
			}
		}
		if bound := scratch.prefixes.limit(data, 15); bound != 48 {
			t.Fatalf("crowded prefix limited to %d", bound)
		}
		scratch.release()
	}
}
