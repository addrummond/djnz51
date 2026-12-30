package bench

import (
	"fmt"
	"math/rand/v2"
	"strings"
)

// Model the same byte through its direct name and through either pointer.
// A statement has a single store, sequenced after all its operand reads.
func generateMutation(seed uint64, opts ...reduction) (string, batch) {
	r := rand.New(rand.NewPCG(seed, 87))
	type state [6]byte
	type action func(*state)
	var steps []action
	var statements []string

	names := []string{"a", "b", "c", "d", "*p", "*q"}
	index := func(s *state, i int) int {
		if i < 4 {
			return i
		}
		return int(s[i])
	}
	for i := range mutationSteps {
		dst, lhs, rhs := r.IntN(6), r.IntN(6), r.IntN(6)
		op := r.IntN(6)
		cond := r.IntN(6)
		bit := byte(1 << r.IntN(8))
		if r.IntN(3) != 0 {
			bit = 0
		}
		if len(opts) > 0 && opts[0].omit[i] {
			continue
		}
		condition := ""
		if bit != 0 {
			condition = fmt.Sprintf("WHEN(%s, %du) ", names[cond], bit)
		}
		symbol := []string{"+", "-", "^", "|", "&", "*"}[op]
		statements = append(statements, condition+fmt.Sprintf("STORE(%s, %s, %s, %s)", names[dst], names[lhs], symbol, names[rhs]))
		steps = append(steps, func(s *state) {
			if bit != 0 && s[index(s, cond)]&bit == 0 {
				return
			}
			a, b := s[index(s, lhs)], s[index(s, rhs)]
			s[index(s, dst)] = [6]byte{a + b, a - b, a ^ b, a | b, a & b, a * b}[op]
		})
	}

	src := program("mutation", "STEPS "+strings.Join(statements, " \\\n    "))
	return src, wordTrace(r, func(x, y uint16, _ *[4]uint16) uint16 {
		s := state{byte(x), byte(y), byte(y >> 8), byte(x) ^ 165, byte(x & 1), 1 - byte((x>>1)&1)}
		for _, step := range steps {
			step(&s)
		}
		return uint16(s[0]^s[2])<<8 | uint16(s[1]^s[3])
	}, opts...)
}
