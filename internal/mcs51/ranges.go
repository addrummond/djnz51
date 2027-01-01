package mcs51

import (
	"maps"

	"github.com/addrummond/djnz51/internal/ir"
)

// Intervals describe mathematical values of byte and word expressions.
// Wider types keep their ordinary bit-pattern bounds. The empty interval
// denotes an unknown value, including conversions that could wrap.
type interval struct{ lo, hi int64 }

func (r interval) fits(t interval) bool { return t.lo <= r.lo && r.lo <= r.hi && r.hi <= t.hi }

func domain(t ir.Type) interval {
	switch t {
	case ir.Sbyte:
		return interval{-128, 127}
	case ir.Byte:
		return interval{0, 255}
	case ir.Int:
		return interval{-32768, 32767}
	case ir.Uint:
		return interval{0, 65535}
	}
	return interval{1, 0}
}

type divisorWidth uint8

const (
	unknownDivisor divisorWidth = iota
	byteDivisor
	wordDivisor
)

// Signed division operates on magnitudes. A range crossing zero may
// still fit in a byte, and the signed minimum has magnitude 32768.
func (r interval) divisorWidth() divisorWidth {
	switch {
	case r.lo > r.hi:
		return unknownDivisor
	case r.lo >= -255 && r.hi <= 255:
		return byteDivisor
	case r.lo >= 256 || r.hi <= -256:
		return wordDivisor
	default:
		return unknownDivisor
	}
}

type facts map[string]interval

// Refine the two outgoing edges of a comparison. A load can constrain
// another load only for a tracked scalar with no intervening side effects.
func constrain(in facts, name string, op ir.Operation, r interval, k int64, truth bool) facts {
	if !truth {
		switch op {
		case ir.OpLt:
			op = ir.OpGe
		case ir.OpLe:
			op = ir.OpGt
		case ir.OpGt:
			op = ir.OpLe
		case ir.OpGe:
			op = ir.OpLt
		case ir.OpEq:
			op = ir.OpNe
		case ir.OpNe:
			op = ir.OpEq
		}
	}
	switch op {
	case ir.OpLt:
		r.hi = min(r.hi, k-1)
	case ir.OpLe:
		r.hi = min(r.hi, k)
	case ir.OpGt:
		r.lo = max(r.lo, k+1)
	case ir.OpGe:
		r.lo = max(r.lo, k)
	case ir.OpEq:
		r = interval{max(r.lo, k), min(r.hi, k)}
	case ir.OpNe:
		if r.lo == k {
			r.lo++
		} else if r.hi == k {
			r.hi--
		} else {
			return in
		}
	default:
		return in
	}
	if r.lo > r.hi {
		return in
	}
	out := maps.Clone(in)
	if out == nil {
		out = facts{}
	}
	out[name] = r
	return out
}

// Values on a single forward predecessor can be used without a fixed
// point. Drop facts at joins and loop headers. All paths continue to have
// the whole-program bounds computed by scalarBounds.
func (d *demand) refine(f ir.Func, limits map[string]bound) {
	pred := make([]int, len(f.Code))
	pred[0]++
	for pc, i := range f.Code {
		if i.Op == ir.OpJz || i.Op == ir.OpJmp {
			pred[i.Target]++
		}
		if i.Op != ir.OpRet && i.Op != ir.OpJmp {
			pred[pc+1]++
		}
	}
	incoming := map[int]facts{}
	var live facts
	values := make([]interval, len(f.Temps))
	defs := make([]int, len(f.Temps))
	barrier := -1
	for pc, i := range f.Code {
		if pred[pc] != 1 {
			live = nil
		} else if state, ok := incoming[pc]; ok {
			live = state
		}
		switch i.Op {
		case ir.OpStore, ir.OpAStore, ir.OpIndStore, ir.OpCall, ir.OpAsm:
			live = nil
			barrier = pc
			if i.Op != ir.OpCall {
				continue
			}
		case ir.OpJmp:
			if i.Target > pc {
				incoming[i.Target] = live
			}
			live = nil
			continue
		case ir.OpJz:
			yes, no := splitFacts(f, defs, values, limits, live, barrier, i.X)
			live = yes
			if i.Target > pc {
				incoming[i.Target] = no
			}
			continue
		}
		if i.Dst < 0 || i.Op == ir.OpRet || i.Op == ir.OpNop {
			continue
		}
		id := i.Dst
		defs[id] = pc
		if i.Op == ir.OpMod || i.Op == ir.OpDiv {
			d.reduce(f, i, defs, values)
			if width(f.Temps[i.X]) == 2 && !d.bytePair(i) && d.reductions[id].kind == "" {
				if size := values[i.Y].divisorWidth(); size != unknownDivisor {
					if d.divisors == nil {
						d.divisors = make(map[int]divisorWidth)
					}
					d.divisors[id] = size
				}
			}
		}
		t := f.Temps[id]
		base := domain(t)
		values[id] = base
		if base.lo > base.hi {
			continue
		}
		r := base
		switch i.Op {
		case ir.OpConst:
			k := int64(i.Value & uint64(fullBound(t)))
			if k > base.hi {
				k -= base.hi - base.lo + 1
			}
			r = interval{k, k}
		case ir.OpLoad, ir.OpParam:
			if live == nil {
				break
			}
			name := i.Name
			if i.Op == ir.OpParam {
				name = paramKey(i.Value)
			}
			if b, ok := live[name]; ok {
				r = b
			}
		case ir.OpConv:
			r = values[i.X]
		case ir.OpOr:
			// Setting bits cannot decrease either nonnegative operand
			// or carry out of the byte, e.g. a byte divisor ORed with 1.
			x, y := values[i.X], values[i.Y]
			if x.fits(interval{0, 65535}) && y.fits(interval{0, 65535}) {
				r.lo = max(x.lo, y.lo)
				if x.hi <= 255 && y.hi <= 255 {
					r.hi = 255
				}
			}
		case ir.OpAdd, ir.OpSub, ir.OpMul:
			x, y := values[i.X], values[i.Y]
			if x.lo > x.hi || y.lo > y.hi {
				break
			}
			switch i.Op {
			case ir.OpAdd:
				r = interval{x.lo + y.lo, x.hi + y.hi}
			case ir.OpSub:
				r = interval{x.lo - y.hi, x.hi - y.lo}
			case ir.OpMul:
				a, b, c, e := x.lo*y.lo, x.lo*y.hi, x.hi*y.lo, x.hi*y.hi
				r = interval{min(a, b, c, e), max(a, b, c, e)}
			}
		}
		if !r.fits(base) {
			r = base
		}
		if d.max[id] <= bound(base.hi) {
			r.lo = max(0, r.lo)
			r.hi = min(r.hi, int64(d.max[id]))
		}
		if r.lo > r.hi {
			continue
		}
		values[id] = r
		d.signedByte[id] = r.fits(domain(ir.Sbyte))
		if r.lo >= 0 {
			d.max[id] = bound(r.hi)
			d.octet[id] = r.hi <= 255
		}
	}
}

// Follow only conversions that preserve the mathematical value, e.g.
// testing (unsigned char)x cannot constrain the upper byte of x.
func splitFacts(f ir.Func, defs []int, values []interval, limits map[string]bound, live facts, barrier, test int) (facts, facts) {
	cmp := f.Code[defs[test]]
	op := cmp.Op
	switch op {
	case ir.OpLt, ir.OpLe, ir.OpGt, ir.OpGe, ir.OpEq, ir.OpNe:
	default:
		return live, live
	}
	x, y := cmp.X, cmp.Y
	if values[y].lo != values[y].hi {
		if values[x].lo != values[x].hi {
			return live, live
		}
		x, y = y, x
		switch op {
		case ir.OpLt:
			op = ir.OpGt
		case ir.OpLe:
			op = ir.OpGe
		case ir.OpGt:
			op = ir.OpLt
		case ir.OpGe:
			op = ir.OpLe
		}
	}
	v := f.Code[defs[x]]
	for v.Op == ir.OpConv && values[v.X].fits(domain(f.Temps[x])) {
		x = v.X
		v = f.Code[defs[x]]
	}
	if defs[x] <= barrier || values[x].lo > values[x].hi {
		return live, live
	}
	name := v.Name
	switch v.Op {
	case ir.OpParam:
		name = paramKey(v.Value)
	case ir.OpLoad:
		// scalarBounds only tracks nonvolatile, unaliased storage.
		if _, ok := limits[name]; !ok {
			return live, live
		}
	default:
		return live, live
	}
	k := values[y].lo
	return constrain(live, name, op, values[x], k, true), constrain(live, name, op, values[x], k, false)
}
