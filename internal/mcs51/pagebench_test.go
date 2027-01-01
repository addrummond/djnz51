package mcs51

import (
	"fmt"
	"math/rand"
	"testing"
)

func BenchmarkPageInsertion(b *testing.B) {
	for _, n := range []int{40, 128, 512, 1024} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			r := rand.New(rand.NewSource(8031))
			all := make([]routine, n)
			order := make([]*routine, n)
			for i := range all {
				all[i].size = 2 + r.Intn(122)
			}
			for range n * 3 {
				a, c := &all[r.Intn(n)], &all[r.Intn(n)]
				if a != c {
					a.connect(c, 2+r.Intn(a.size-1), r.Intn(c.size))
				}
			}
			var graph clusterScratch
			b.ReportAllocs()
			for b.Loop() {
				pc := 123
				for i := range all {
					order[i] = &all[i]
					all[i].addr = pc
					pc += all[i].size
				}
				graph.orderRoutines(order)
			}
		})
	}
}
