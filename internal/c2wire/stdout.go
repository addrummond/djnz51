package c2wire

// A complete character has a sync pulse, eight LSB-first bits and a
// terminating pulse. Slide over falling edges to recover after a late
// attach, a missed GPIO event or an interruption in the middle of a byte.
type C2DDecoder struct {
	edges [20]uint64
	n     int
	seq   uint32
}

func (d *C2DDecoder) Edge(timestamp uint64, rising bool, seq uint32) (byte, bool) {
	if seq != d.seq+1 || rising != (d.n%2 == 1) || d.n > 0 && timestamp <= d.edges[d.n-1] {
		d.n = 0
	}
	d.seq = seq
	if d.n == 0 && rising {
		return 0, false
	}
	d.edges[d.n] = timestamp
	d.n++
	if d.n < len(d.edges) {
		return 0, false
	}
	b, ok := decodeCharacter(d.edges)
	if ok {
		d.n = 0
	} else {
		d.n = copy(d.edges[:], d.edges[2:])
	}
	return b, ok
}

func decodeCharacter(edges [20]uint64) (byte, bool) {
	// The first low spans eight ticks. Allow edge timestamp jitter while
	// keeping the short and long pulse windows disjoint.
	tick := (edges[1] - edges[0]) / 8
	if tick == 0 {
		return 0, false
	}
	matches := func(i int, units uint64) bool {
		w := edges[i+1] - edges[i]
		return w >= units*tick-tick/2 && w <= units*tick+tick/2
	}
	if !matches(1, 1) || !matches(18, 1) {
		return 0, false
	}
	var b byte
	for i := range 8 {
		k := 2 + i*2
		if matches(k, 3) && matches(k+1, 1) {
			b |= 1 << i
		} else if !matches(k, 1) || !matches(k+1, 3) {
			return 0, false
		}
	}
	return b, true
}
