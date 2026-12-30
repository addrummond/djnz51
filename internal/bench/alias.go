package bench

import (
	"fmt"
	"math/rand/v2"
)

// The pointers can coincide on either call. Each store is sequenced
// before the next load, including the load used for the return value.
func generateAlias(seed uint64, opts ...reduction) (string, batch) {
	r := rand.New(rand.NewPCG(seed, 82))
	a, b := operations[r.IntN(len(operations))], operations[r.IntN(len(operations))]
	k := uint16(r.Uint32())
	mask := 1 << r.IntN(8)
	simplifyOperations(opts, &a, &b)
	src := program("alias",
		fmt.Sprintf("MASK %du", mask),
		"TRUE_EXPR "+a.expr,
		"FALSE_EXPR "+b.expr,
		fmt.Sprintf("OFFSET %du", k),
	)
	step := func(x, y uint16) uint16 {
		if (x^y)&uint16(mask) != 0 {
			return a.eval(x, y)
		}
		return b.eval(x, y)
	}
	update := func(p, q *uint16, v uint16) uint16 {
		saved := *q
		*p = step(*p+v, saved)
		*q += *p ^ v
		return (*p + saved) ^ *q
	}
	return src, wordTrace(r, func(x, y uint16, h *[4]uint16) uint16 {
		i, j := x&3, (x>>2)&3
		delta := int(byte(x)) - 128
		z := y + uint16(delta*3) + k
		first := update(&h[i], &h[j], z)
		var second uint16
		if first < x || i == j {
			second = update(&h[j], &h[i], first^x)
		} else {
			second = step(z, first)
		}
		return (first + second) ^ (z + h[j]) ^ uint16(byte(delta+17))
	}, opts...)
}

func generatePromotion(seed uint64, opts ...reduction) (string, batch) {
	r := rand.New(rand.NewPCG(seed, 83))
	k := uint16(r.Uint32())
	src := program("promotion",
		fmt.Sprintf("OFFSET %du", k),
	)
	return src, wordTrace(r, func(x, y uint16, _ *[4]uint16) uint16 {
		delta := int(byte(x)) - 128
		return (y + uint16(delta) + k) ^ uint16(byte(delta+17))
	}, opts...)
}
