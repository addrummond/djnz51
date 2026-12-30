package ir

// A bound comparison can be true on every path to a second test without
// either operand having a known numerical value. Keep the operand types
// and the type of the comparison so promotions cannot change its meaning.
type guardOperand struct {
	op    Operation
	name  string
	value uint64
	typ   Type
}

type boundGuard struct {
	left, right guardOperand
	typ         Type
}

type guardFacts map[boundGuard]bool

func (g guardFacts) forget(name string) {
	for k := range g {
		if k.left.name == name || k.right.name == name {
			delete(g, k)
		}
	}
}

// Match a comparison of private scalars, parameters and constants with
// at most one integer conversion each. Stop before any intervening write.
func comparisonGuard(f *Func, start, pc int, private map[string]bool) (boundGuard, bool, bool) {
	var key boundGuard
	if pc <= start {
		return key, false, false
	}
	cmp := f.Code[pc-1]
	if cmp.Dst != f.Code[pc].X {
		return key, false, false
	}
	x, y := cmp.X, cmp.Y
	switch cmp.Op {
	case OpGt, OpLe:
		x, y = y, x
	case OpLt, OpGe:
	default:
		return key, false, false
	}
	key.typ = f.Temps[x]
	if key.typ.real() {
		return key, false, false
	}
	var cx, cy bool
	for k := pc - 2; k >= start && k >= pc-5; k-- {
		i := f.Code[k]
		if i.Atomic != nil || i.Volatile || i.IntToPtr || i.DepthLimit {
			return key, false, false
		}
		switch i.Op {
		case OpConv, OpParam, OpConst, OpLoad:
		default:
			return key, false, false
		}
		id, converted, operand := &x, &cx, &key.left
		if i.Dst == y {
			id, converted, operand = &y, &cy, &key.right
		}
		if i.Dst != *id || f.Temps[i.Dst].real() {
			return key, false, false
		}
		if i.Op == OpConv {
			if *converted {
				return key, false, false
			}
			*converted = true
			*id = i.X
			continue
		}
		if i.Op == OpLoad && !private[i.Name] {
			return key, false, false
		}
		*operand = guardOperand{i.Op, i.Name, i.Value, f.Temps[i.Dst]}
		*id = -1
		if x < 0 && y < 0 {
			return key, cmp.Op == OpLt || cmp.Op == OpGt, true
		}
	}
	return key, false, false
}
