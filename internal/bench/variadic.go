package bench

import (
	"fmt"
	"math/rand/v2"
)

// Use an unsigned int as the last named parameter so default promotions
// preserve its type. Consume each argument once and fold all four words.
func generateVariadic(seed uint64, opts ...reduction) (string, batch) {
	r := rand.New(rand.NewPCG(seed, 85))
	k := r.Uint64()
	n := 1 + r.IntN(63)
	src := program("variadic",
		fmt.Sprintf("SHIFT %d", n),
		fmt.Sprintf("INITIAL %dULL", k),
	)
	return src, wordTrace(r, func(x, y uint16, _ *[4]uint16) uint16 {
		v := (k ^ uint64(x)<<48) + uint64(byte(y))
		v ^= uint64(y) << n
		return x + uint16(v^v>>16^v>>32^v>>48)
	}, opts...)
}
