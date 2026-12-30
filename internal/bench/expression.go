package bench

import (
	"fmt"
	"math/rand/v2"
	"strings"
)

// Every subtree produces an unsigned int. Keep calls pure so argument
// evaluation order cannot change the result.
func expression(r *rand.Rand, depth int) operation {
	if depth == 0 || r.IntN(7) == 0 {
		switch r.IntN(5) {
		case 0:
			k := uint16(r.Uint32())
			return operation{fmt.Sprintf("%du", k), func(x, y uint16) uint16 { return k }}
		case 1, 2:
			return operation{"x", func(x, y uint16) uint16 { return x }}
		default:
			return operation{"y", func(x, y uint16) uint16 { return y }}
		}
	}
	a := expression(r, depth-1)
	kind := r.IntN(14)
	switch kind {
	case 0:
		return operation{"(~" + a.expr + ")", func(x, y uint16) uint16 { return ^a.eval(x, y) }}
	case 1:
		return operation{"((unsigned int)(unsigned char)" + a.expr + ")", func(x, y uint16) uint16 { return uint16(byte(a.eval(x, y))) }}
	case 2:
		return operation{"((unsigned int)((int)(" + a.expr + " & 255u) - 128))", func(x, y uint16) uint16 { return (a.eval(x, y) & 255) - 128 }}
	}
	b := expression(r, depth-1)
	switch kind {
	case 3, 4:
		c := expression(r, depth-1)
		return operation{"(" + a.expr + " < " + b.expr + " ? " + c.expr + " : " + a.expr + ")", func(x, y uint16) uint16 {
			v := a.eval(x, y)
			if v < b.eval(x, y) {
				return c.eval(x, y)
			}
			return v
		}}
	case 5, 6:
		return operation{"combine(" + a.expr + ", " + b.expr + ")", func(x, y uint16) uint16 {
			u, v := a.eval(x, y), b.eval(x, y)
			return (u + v) ^ (u >> 3)
		}}
	}
	// The first eight operations use unsigned operands and mask
	// shift counts and divisors even for arbitrary subexpressions.
	index := r.IntN(8)
	op := operations[index]
	return operation{fmt.Sprintf("OP%d(%s,%s)", index, a.expr, b.expr), func(x, y uint16) uint16 {
		return op.eval(a.eval(x, y), b.eval(x, y))
	}}
}

func generateExpression(seed uint64, opts ...reduction) (string, batch) {
	r := rand.New(rand.NewPCG(seed, 86))
	a, b := expression(r, 3), expression(r, 3)
	simplifyOperations(opts, &a, &b)
	defs := []string{"FIRST " + a.expr, "SECOND " + b.expr}
	if strings.Contains(a.expr, "combine(") || strings.Contains(b.expr, "combine(") {
		defs = append(defs, "USE_COMBINE 1")
	}
	for i, op := range operations[:8] {
		defs = append(defs, fmt.Sprintf("OP%d(x,y) (%s)", i, op.expr))
	}
	src := program("expression", defs...)
	return src, wordTrace(r, func(x, y uint16, _ *[4]uint16) uint16 {
		y ^= a.eval(x, y)
		return b.eval(x, y) + y
	}, opts...)
}
