package ir

// Bound loop tracing by the largest supported XDATA space.
const maxCopyBytes = 4096

// ByteCopy describes a closed, unit-stride array transfer. The backend
// chooses instructions after the two arrays have been placed.
type ByteCopy struct {
	Start, End, Offset, Count int
	Src, Dst                  string
}

// ByteCopies uses the same control-flow and counter proof as unrolling.
// Only the two byte accesses may be observable. Their order is preserved.
func (f Func) ByteCopies() []ByteCopy {
	var copies []ByteCopy
	store := -1
	for end, back := range f.Code {
		if back.Op == OpAStore {
			store = end
		}
		if (back.Op != OpJmp && back.Op != OpJz) || back.Target > store || back.Target >= end {
			continue
		}
		l := traceCountedLoop(f, end, maxCopyBytes)
		if l == nil || l.observed || len(l.values) < 2 || l.values[0] > maxCopyBytes-uint64(len(l.values)) {
			continue
		}
		consecutive := true
		for j, v := range l.values {
			if v != l.values[0]+uint64(j) {
				consecutive = false
				break
			}
		}
		if !consecutive {
			continue
		}
		if c, ok := f.byteCopy(l); ok {
			copies = append(copies, c)
		}
	}
	return copies
}

func (f Func) byteCopy(l *countedLoop) (ByteCopy, bool) {
	var c ByteCopy
	last := l.values[len(l.values)-1]
	fits := func(t Type) bool {
		if t.real() {
			return false
		}
		high := t.mask()
		if t.Signed() {
			high >>= 1
		}
		return last <= high
	}
	if !fits(l.local.Type) {
		return c, false
	}
	index := map[int]bool{}
	loaded := -1
	for pc := l.body; pc < l.latch; pc++ {
		i := f.Code[pc]
		if i.Atomic != nil {
			return c, false
		}
		switch i.Op {
		case OpLoad:
			if i.Name != l.local.Name {
				return c, false
			}
			index[i.Dst] = true
		case OpConv:
			if !index[i.X] || !fits(f.Temps[i.Dst]) {
				return c, false
			}
			index[i.Dst] = true
		case OpALoad:
			if loaded >= 0 || !index[i.X] || !f.Temps[i.Dst].IsByte() {
				return c, false
			}
			loaded, c.Src = i.Dst, i.Name
		case OpAStore:
			if pc != l.latch-1 || loaded < 0 || i.X != loaded || !index[i.Y] {
				return c, false
			}
			c.Dst = i.Name
		default:
			return c, false
		}
	}
	c.Start, c.End, c.Offset, c.Count = l.init, l.end, int(l.values[0]), len(l.values)
	return c, c.Dst != ""
}
