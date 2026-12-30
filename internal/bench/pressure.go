package bench

import (
	"fmt"
	"math/rand/v2"
)

// Both siblings call the same leaf. Keep parameters, partial results and
// loop state live across the calls, then consume them after the branches join.
func generatePressure(seed uint64, opts ...reduction) (string, batch) {
	r := rand.New(rand.NewPCG(seed, 85))
	pick := func() operation { return operations[r.IntN(len(operations))] }
	a, b, c := pick(), pick(), pick()
	k := uint16(r.Uint32())
	mask := uint16(1) << r.IntN(16)
	simplifyOperations(opts, &a, &b, &c)
	src := program("pressure",
		"LEAF "+a.expr,
		"LEFT "+b.expr,
		"RIGHT "+c.expr,
		fmt.Sprintf("KEY %du", k),
		fmt.Sprintf("INVERSE %du", ^k),
		fmt.Sprintf("MASK %du", mask),
	)
	leaf := func(x, y uint16) uint16 { return a.eval(x, y) ^ (x + k) }
	left := func(x, y uint16) uint16 {
		s := b.eval(x, y)
		t := leaf(y, s)
		return (t + leaf(x, t)) ^ (s + y)
	}
	right := func(x, y uint16) uint16 {
		s := c.eval(x, y)
		t := leaf(s, x)
		return (t ^ leaf(t, y)) + (s ^ x)
	}
	return src, wordTrace(r, func(x, y uint16, _ *[4]uint16) uint16 {
		u, v := x+k, y^(^k)
		var first, second uint16
		for i := uint16(0); i < 3; i++ {
			first = left(u, v)
			if (first^y)&mask != 0 {
				second = right(v, first)
			} else {
				second = left(first, u)
			}
			v += first ^ x ^ i
			u ^= second + y
		}
		return (u + v) ^ (first - second)
	}, opts...)
}
