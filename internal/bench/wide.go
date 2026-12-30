package bench

import (
	"fmt"
	"math/rand/v2"
)

// Vary the switch arms independently. Carry the full word around the
// backedge and fold both halves into the externally observable result.
func generateWide(seed uint64, opts ...reduction) (string, batch) {
	r := rand.New(rand.NewPCG(seed, 84))
	k := r.Uint32()
	n := 1 + r.IntN(31)
	ops := []struct {
		expr string
		eval func(uint32, uint32) uint32
	}{
		{"v + w", func(v, w uint32) uint32 { return v + w }},
		{"v - w", func(v, w uint32) uint32 { return v - w }},
		{"v * (w | 1UL)", func(v, w uint32) uint32 { return v * (w | 1) }},
		{"ROTATE", func(v, w uint32) uint32 { return v<<n | v>>(32-n) }},
		{"v ^ (w >> (v & 31UL))", func(v, w uint32) uint32 { return v ^ (w >> (v & 31)) }},
		{"w ^ (v << (w & 31UL))", func(v, w uint32) uint32 { return w ^ (v << (w & 31)) }},
	}
	order := r.Perm(len(ops))
	src := program("wide",
		fmt.Sprintf("INITIAL %dUL", k),
		fmt.Sprintf("SHIFT %d", n),
		"CASE0 "+ops[order[0]].expr,
		"CASE1 "+ops[order[1]].expr,
		"CASE2 "+ops[order[2]].expr,
		"DEFAULT_CASE "+ops[order[3]].expr,
	)
	return src, wordTrace(r, func(x, y uint16, _ *[4]uint16) uint16 {
		v, w := uint32(x)<<16|uint32(y), k
		for j := uint32(0); j < 5; j++ {
			arm := (v ^ uint32(x) ^ j) & 3
			v = ops[order[arm]].eval(v, w)
			if arm == 1 {
				continue
			}
			w += v ^ j
			if byte(w) == byte(x) {
				break
			}
		}
		v ^= w
		return uint16(v ^ (v >> 16))
	}, opts...)
}
