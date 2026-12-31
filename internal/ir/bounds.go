package ir

// Bound is an upper bound on the unsigned bit pattern. Negative signed
// inputs need their full promoted width, including sign extension.
type Bound uint64

// UnsignedBounds propagates whole-value limits through scalar operations.
// The caller supplies proven limits for loads, parameters and call results.
func (f *Func) UnsignedBounds(input func(Inst) (Bound, bool)) []Bound {
	v := make([]Bound, len(f.Temps))
	// Only right shifts need literal counts. Zero leaves the bound
	// unchanged for a variable shift, and all counts at least 64
	// shift out the entire bound. Keep one byte per temporary.
	shift := make([]byte, len(f.Temps))
	for id, t := range f.Temps {
		v[id] = Bound(t.mask())
	}
	for _, i := range f.Code {
		if i.Dst < 0 || i.Dst >= len(v) {
			continue
		}
		t := f.Temps[i.Dst]
		full := Bound(t.mask())
		n := full
		switch i.Op {
		case OpParam, OpCall, OpLoad:
			if b, ok := input(i); ok {
				n = b
			}
		case OpConst:
			shift[i.Dst] = byte(min(i.Value, 64))
			n = Bound(i.Value)
		case OpConv:
			src := f.Temps[i.X]
			if !src.Signed() || v[i.X] <= Bound(src.mask())/2 {
				n = v[i.X]
			}
		case OpEq, OpNe, OpLt, OpLe, OpGe, OpGt:
			n = 1
		case OpAnd:
			n = min(v[i.X], v[i.Y])
		case OpOr, OpXor, OpAdd:
			// Saturate instead of wrapping the upper bound at 64 bits.
			if v[i.X] <= full-v[i.Y] {
				n = v[i.X] + v[i.Y]
			}
		case OpMul:
			if v[i.Y] == 0 || v[i.X] <= full/v[i.Y] {
				n = v[i.X] * v[i.Y]
			}
		case OpShl:
			if v[i.Y] < 64 && v[i.X] <= full>>v[i.Y] {
				n = v[i.X] << v[i.Y]
			}
		case OpShr:
			if !t.Signed() || v[i.X] <= full/2 {
				n = v[i.X] >> shift[i.Y]
			}
		case OpDiv, OpMod:
			if !t.Signed() || v[i.X] <= full/2 && v[i.Y] <= full/2 {
				n = v[i.X]
				if i.Op == OpMod && v[i.Y] > 0 {
					n = min(n, v[i.Y]-1)
				}
			}
		default:
			continue
		}
		v[i.Dst] = min(n, full)
	}
	return v
}
