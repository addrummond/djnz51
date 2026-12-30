package bench

import (
	"strconv"
	"strings"

	"github.com/addrummond/djnz51/internal/sim"
)

// Build the display string in reading order using decimal text as the oracle.
// Every fractional value has at least one digit before the decimal point.
func glyphs(value uint32, places int) []byte {
	digits := strconv.FormatUint(uint64(value), 10)
	digits = strings.Repeat("0", max(0, places+1-len(digits))) + digits
	var out []byte
	for i := range len(digits) {
		if len(digits)-i == places {
			out = append(out, 0x47)
		}
		out = append(out, 1+5*(digits[i]-'0'))
	}
	return out
}

func formatBatches(withPixels bool) []batch {
	values := []uint32{0, 1, 9, 255, 256, 65535, 65536, 0x7fffffff, 0x80000000, 0xffffffff}
	for n := uint32(10); ; n *= 10 {
		values = append(values, n-1, n, n+1)
		if n == 1000000000 {
			break
		}
	}
	var result []batch
	for _, value := range values {
		var b batch
		send := func(op, arg, want byte) {
			b.Commands = append(b.Commands, sim.Command{Command: op, Sample: arg})
			b.Want = append(b.Want, want)
		}
		if withPixels {
			for n := range 80 {
				send(64+byte(n), byte(value)+byte(n), 0)
			}
		}
		for places := range 10 {
			for shift := 24; shift >= 0; shift -= 8 {
				send(1, byte(value>>shift), 0)
			}
			send(2, byte(places), 0)
			check := func(s []byte) {
				send(5, 0, 0xa5)
				for i, g := range s {
					send(5, byte(i+1), g)
				}
				send(5, byte(len(s)+1), 0)
				send(5, 14, 0x5a)
			}
			s := glyphs(value, places)
			check(s)
			if withPixels {
				sample := byte(value >> places)
				send(32+byte(places&7), sample, pixelSplat(sample<<(places&7)))
			}
			send(4, 0x35, 0)
			check(append(s, 0x35))
		}
		if withPixels {
			for n := range 80 {
				send(6, byte(n), byte(value)+byte(n))
			}
		}
		b.Commands = append(b.Commands, sim.Command{Command: sim.Finish})
		result = append(result, b)
	}
	if withPixels {
		pixels := pixelBatches()
		for i := range pixels[0].Want {
			pixels[0].Commands[i].Command = 7
		}
		result = append(result, pixels...)
	}
	return result
}
