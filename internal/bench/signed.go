package bench

import (
	"fmt"
	"math/rand/v2"
)

// Form signed operands by subtracting in long, keeping every conversion
// in range. The divisor has magnitude >= 2, even for the signed minimum.
func generateSigned(seed uint64, opts ...reduction) (string, batch) {
	r := rand.New(rand.NewPCG(seed, 88))
	k := int(r.Uint32() & 32767)
	sign := 1
	if r.IntN(2) == 0 {
		sign = -1
	}
	width := "int"
	scale := 1
	if r.IntN(2) == 0 {
		width = "long"
		scale = 65535
	}
	div := []int{2, 3, 7, 10, 127, 128, 129, 255, 256, 257, 16384, 32767}[r.IntN(12)]
	den := fmt.Sprintf("DENOMINATOR %d", div*sign)
	dyn := r.IntN(2) == 0
	if dyn {
		den = fmt.Sprintf("DIVISOR_SIGN %d", sign)
	}
	src := program("signed",
		"WORD "+width,
		fmt.Sprintf("SCALE %dL", scale),
		den,
		fmt.Sprintf("OFFSET %du", k),
	)
	return src, wordTrace(r, func(x, y uint16, _ *[4]uint16) uint16 {
		n := (int(x) - 32768) * scale
		d := div * sign
		if dyn {
			d = sign * (int(y&16383) + 2)
		}
		q, rem, b := n/d, n%d, int(byte(y))-128
		v := uint16(q) ^ uint16(rem)
		if q < b {
			v += uint16(k)
		}
		if rem > b {
			v ^= 0x8001
		}
		return v ^ uint16(uint32(q)>>16)
	}, opts...)
}
