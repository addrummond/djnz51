package mcs51

import (
	"encoding/binary"
	"math/bits"
)

const outlineLimit = 48
const crowdedPrefix = 8

// Check at most seven starts in a bucket. A crowded bucket simply
// admits every length to the exact matcher. Offsets fit in 16 bits for
// a single code space. Larger streams use the four-byte filter alone.
type outlinePrefix struct {
	first uint16
	count byte
}

type outlineIndex struct {
	short [65536]byte
	long  []outlinePrefix
	prev  []uint16
	shift uint
}

func shortHash(s []byte) uint16 { return uint16(binary.LittleEndian.Uint32(s) * 0x9e3779b1 >> 16) }

func (x *outlineIndex) bucket(s []byte) *outlinePrefix {
	return &x.long[binary.LittleEndian.Uint64(s)*0x9e3779b97f4a7c15>>x.shift]
}

func (x *outlineIndex) build(data []byte, lengths []int) {
	x.long = x.long[:0]
	if len(data) <= 1<<16 {
		log := bits.Len(uint(2 * len(data)))
		x.shift = uint(64 - log)
		resizeScratch(&x.long, 1<<log)
		resizeScratch(&x.prev, len(data))
	}
	p := 0
	for _, size := range lengths {
		// Labels at the same byte offset cannot contribute separate
		// disjoint occurrences of a nonempty sequence.
		if size <= 0 {
			continue
		}
		if p+4 > len(data) {
			break
		}
		k := shortHash(data[p:])
		if x.short[k] < 6 {
			x.short[k]++
		}
		if len(x.long) > 0 && p+8 <= len(data) {
			b := x.bucket(data[p:])
			if b.count < crowdedPrefix {
				b.count++
				x.prev[p] = b.first
				b.first = uint16(p + 1)
			}
		}
		p += size
	}
}

// Even if every occurrence of a prefix yields a disjoint site, the
// body must pay for all its calls and one copy ending in RET. A final
// tail jump costs at least as much. Six sites suffice for the minimum
// profitable length with either two- or three-byte calls.
func (x *outlineIndex) minimum(data []byte, callSize int) int {
	count := int(x.short[shortHash(data)])
	if count < 2 {
		return outlineLimit + 1
	}
	return max(4, callSize+1+(callSize+1)/(count-1))
}

// Ignore barriers, branch targets and instruction boundaries here.
// A candidate must occur at least twice at disjoint sites to save space.
// If its first occurrence has no later disjoint partner all other
// occurrences overlap it. Otherwise the exact matcher sees every site
// disjoint from that first occurrence and takes the same greedy subset.
func (x *outlineIndex) limit(data []byte, start int) int {
	if len(x.long) == 0 {
		return outlineLimit
	}
	if start+8 > len(data) {
		return 7
	}
	b := x.bucket(data[start:])
	if b.count >= crowdedPrefix {
		return outlineLimit
	}
	match := 7
	for v := b.first; v != 0; {
		other := int(v) - 1
		v = x.prev[other]
		hi, lo := max(start, other), min(start, other)
		end := min(outlineLimit, hi-lo, len(data)-hi)
		if end <= match || data[start+match] != data[other+match] {
			continue
		}
		n := 0
		for ; n+8 <= end; n += 8 {
			diff := binary.LittleEndian.Uint64(data[start+n:]) ^ binary.LittleEndian.Uint64(data[other+n:])
			if diff != 0 {
				n += bits.TrailingZeros64(diff) / 8
				break
			}
		}
		for n < end && data[start+n] == data[other+n] {
			n++
		}
		match = max(match, n)
	}
	return match
}
