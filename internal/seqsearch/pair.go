package main

import (
	"fmt"
	"math/rand/v2"
)

// Bits 0..8 hold A and carry, bits 9..16 hold the current R0.
const registerMask = 255 << 9

type samples [32]uint32

func sampleInputs() (s samples) {
	rng := rand.New(rand.NewPCG(51, 8051))
	for i := range s {
		if i < 16 {
			a := []uint32{0, 1, 15, 127, 128, 240, 254, 255}[i/2]
			s[i] = a | uint32(i%2)<<8 | (a^uint32(i%2)*255)<<9
		} else {
			s[i] = rng.Uint32N(1 << 17)
		}
	}
	return
}

func step(op instruction, x uint32) uint32 {
	r := x >> 9
	switch op.code[0] {
	case 0x08:
		r = (r + 1) & 255
	case 0x18:
		r = (r - 1) & 255
	case 0x78:
		r = uint32(op.code[1])
	case 0xf8:
		r = x & 255
	case 0xc8:
		return (x & 256) | r | (x&255)<<9
	default:
		if len(op.steps) > 1 {
			return r<<9 | uint32(op.steps[r][x&511])
		}
		return r<<9 | uint32(op.steps[0][x&511])
	}
	return r<<9 | x&511
}

func advance(op instruction, in *samples) (out samples) {
	for i, v := range in {
		out[i] = step(op, v)
	}
	return
}

func decodePair(code string, lookup map[string]instruction) ([]instruction, error) {
	var seq []instruction
	for len(code) > 0 {
		op, ok := lookup[code[:1]]
		if !ok && len(code) >= 2 {
			op, ok = lookup[code[:2]]
			if !ok {
				switch code[0] {
				case 0x24, 0x34, 0x94, 0x54, 0x44, 0x64, 0x74, 0x78:
					op = makeInstruction(code[:2], false)
					lookup[op.code] = op
					ok = true
				}
			}
		}
		if !ok {
			return nil, fmt.Errorf("unsupported pair instruction at %x", code)
		}
		seq = append(seq, op)
		code = code[len(op.code):]
	}
	return seq, nil
}

func equivalent(left, right []instruction, mask uint32) bool {
	for x := range uint32(1 << 17) {
		a, b := x, x
		for _, op := range left {
			a = step(op, a)
		}
		for _, op := range right {
			b = step(op, b)
		}
		if (a^b)&mask != 0 {
			return false
		}
	}
	return true
}

// Fingerprints prune the search only. Collisions can hide candidates but
// never establish equivalence, including when only a subset of outputs is live.
func searchPairs(inputs []string, limit int, mask uint32, emit func(string, string)) error {
	ops := vocabulary(true)
	for _, b := range []byte{0x08, 0x18, 0xc8, 0xf8} {
		ops = append(ops, instruction{code: string([]byte{b})})
	}
	for _, k := range []byte{0, 1, 255} {
		ops = append(ops, instruction{code: string([]byte{0x78, k})})
	}
	lookup := map[string]instruction{}
	for _, op := range ops {
		lookup[op.code] = op
	}
	type target struct {
		code string
		seq  []instruction
	}
	want := map[samples][]target{}
	project := func(s samples) samples {
		for i := range s {
			s[i] &= mask
		}
		return s
	}
	root := sampleInputs()
	maxCost := 0
	for _, code := range inputs {
		seq, err := decodePair(code, lookup)
		if err != nil {
			return err
		}
		s := root
		for _, op := range seq {
			s = advance(op, &s)
		}
		key := project(s)
		want[key] = append(want[key], target{code, seq})
		maxCost = max(maxCost, len(code)-1)
	}
	enumerate(ops, min(limit, maxCost), root, advance, func(s samples, code string) bool {
		key := project(s)
		group := want[key]
		if len(group) == 0 {
			return false
		}
		seq, err := decodePair(code, lookup)
		if err != nil {
			panic(err)
		}
		keep := group[:0]
		for _, orig := range group {
			if len(code) >= len(orig.code) {
				continue
			}
			if equivalent(orig.seq, seq, mask) {
				emit(orig.code, code)
			} else {
				keep = append(keep, orig)
			}
		}
		if len(keep) == 0 {
			delete(want, key)
		} else {
			want[key] = keep
		}
		return len(want) == 0
	})
	return nil
}
