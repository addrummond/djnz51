package ir

import (
	"fmt"
	"slices"
)

// Evaluate side-effect-free expressions at every possible body entry.
// Only the induction variable and literal constants supply inputs. A
// conditional use can only see a subset of these values, so a proof over
// the full sequence also holds on paths that skip the use.
func (l *countedLoop) sequences(f *Func) (map[int][]uint64, map[int]bool) {
	derived := map[int]bool{}
	seq := map[int][]uint64{}
	for _, i := range f.Code[l.body:l.latch] {
		if !i.definesTemp() || i.Atomic != nil || i.Volatile || i.DepthLimit || i.IntToPtr || f.Temps[i.Dst].real() {
			continue
		}
		switch i.Op {
		case OpLoad:
			if i.Name == l.local.Name {
				seq[i.Dst] = l.values
				derived[i.Dst] = true
			}
			continue
		case OpConst:
		case OpConv:
			if seq[i.X] == nil {
				continue
			}
		case OpAdd, OpSub, OpMul, OpShl, OpShr, OpAnd, OpOr, OpXor, OpLt, OpLe, OpGt, OpGe, OpEq, OpNe:
			if seq[i.X] == nil || seq[i.Y] == nil {
				continue
			}
		default:
			continue
		}
		values := make([]uint64, len(l.values))
		for k := range values {
			var x, y int64
			if i.Op != OpConst {
				x = signedValue(seq[i.X][k], f.Temps[i.X])
			}
			if i.Op != OpConst && i.Op != OpConv {
				y = signedValue(seq[i.Y][k], f.Temps[i.Y])
			}
			v, msg := constantValue(i, f.Temps, x, y, true)
			if msg != "" {
				values = nil
				break
			}
			values[k] = uint64(v) & f.Temps[i.Dst].mask()
		}
		if values != nil {
			seq[i.Dst] = values
			i.operands(func(id *int) {
				if derived[*id] {
					derived[i.Dst] = true
				}
			})
		}
	}
	return seq, derived
}

// Arithmetic recurrences use the destination's modular representation.
// A pointer recurrence must instead have a constant byte displacement
// within the original object, even when a narrow subscript wraps.
func stride(values []uint64, mask uint64) (uint64, bool) {
	if len(values) < 2 {
		return 0, false
	}
	step := (values[1] - values[0]) & mask
	for j := 2; j < len(values); j++ {
		if (values[j]-values[j-1])&mask != step {
			return 0, false
		}
	}
	return step, true
}

type recurrence struct {
	base        string
	typ         Type
	first, step uint64
}

// Give identical expressions one private slot. Update it at the latch,
// including on continue paths, independently of which uses executed.
func (l *countedLoop) reduce(p *Program, f *Func, code []Inst, edits map[int][]Inst, drop []bool) bool {
	seq, derived := l.sequences(f)
	slots := map[recurrence]string{}
	emit := func(pc int, t Type, i Inst) int {
		if t != Void {
			i.Dst = len(f.Temps)
			f.Temps = append(f.Temps, t)
		}
		edits[pc] = append(edits[pc], i)
		return i.Dst
	}
	slot := func(r recurrence) string {
		if name, ok := slots[r]; ok {
			return name
		}
		name := fmt.Sprintf("@iv.%s.%d", f.Name, len(f.Locals))
		slots[r] = name
		f.Locals = append(f.Locals, Global{Name: name, Type: r.typ})
		t := r.typ
		if r.base != "" {
			t = Byte
			if r.first > 255 {
				t = Uint
			}
		}
		initStart, latchStart := len(edits[l.init]), len(edits[l.latch])
		first := emit(l.init, t, Inst{Op: OpConst, Value: r.first})
		if r.base != "" {
			first = emit(l.init, r.typ, Inst{Op: OpAddr, Name: r.base, X: first, WideIndex: t == Uint})
		}
		emit(l.init, Void, Inst{Op: OpStore, Name: name, X: first})
		x := emit(l.latch, r.typ, Inst{Op: OpLoad, Name: name})
		t = r.typ
		if t.IsByte() {
			t = Int
		}
		op, k := OpAdd, r.step
		if neg := (-k) & r.typ.mask(); neg < k {
			op, k = OpSub, neg
		}
		y := emit(l.latch, t, Inst{Op: OpConst, Value: k})
		if t != r.typ {
			x = emit(l.latch, t, Inst{Op: OpConv, X: x})
		}
		x = emit(l.latch, t, Inst{Op: op, X: x, Y: y})
		if t != r.typ {
			x = emit(l.latch, r.typ, Inst{Op: OpConv, X: x})
		}
		emit(l.latch, Void, Inst{Op: OpStore, Name: name, X: x})
		if p.Listing {
			note := Optimization{Kind: "initial", Symbol: r.base, First: r.first, Step: k, Subtract: op == OpSub, Header: code[l.head].Line}
			markOperations(edits[l.init][initStart:], &note)
			update := note
			update.Kind = "advance"
			markOperations(edits[l.latch][latchStart:], &update)
		}
		return name
	}
	needed := map[int]bool{}
	changed := false
	liveCounter := l.observed
	for pc := l.latch - 1; pc >= l.body; pc-- {
		i := &code[pc]
		if i.Op == OpJz {
			if v := seq[i.X]; derived[i.X] && !slices.ContainsFunc(v, func(x uint64) bool { return (x == 0) != (v[0] == 0) }) {
				p.removedTest(*i, v[0] != 0)
				if v[0] == 0 {
					i.Op = OpJmp
				} else {
					drop[pc] = true
				}
				changed = true
				continue
			}
		}
		if (i.Op == OpALoad || i.Op == OpAStore) && i.Atomic == nil {
			index, value := i.X, i.Dst
			if i.Op == OpAStore {
				index, value = i.Y, i.X
			}
			v := seq[index]
			if step, ok := stride(v, ^uint64(0)); ok && step != 0 {
				if size, vol := arrayInfo(p, f, i.Name); size >= f.Temps[value].Width() && slices.Max(v) <= uint64(size-f.Temps[value].Width()) {
					t := p.pointerType()
					name := slot(recurrence{i.Name, t, v[0], step & t.mask()})
					ptr := emit(pc, t, Inst{Op: OpLoad, Name: name})
					i.Name, i.Volatile, i.WideIndex = "", i.Volatile || vol, false
					if i.Op == OpALoad {
						i.Op, i.X = OpIndLoad, ptr
					} else {
						i.Op, i.Y, i.Dst = OpIndStore, ptr, -1
					}
					changed = true
				}
			}
		}
		if i.definesTemp() && seq[i.Dst] != nil {
			if !needed[i.Dst] {
				drop[pc] = true
				continue
			}
			v, t := seq[i.Dst], f.Temps[i.Dst]
			if step, ok := stride(v, t.mask()); ok && derived[i.Dst] && i.Op != OpLoad {
				if step == 0 {
					i.Op, i.Value = OpConst, v[0]
				} else {
					// Never synthesize signed overflow on the unused last update.
					storage := unsignedStorage(t)
					if slices.Max(v) <= 255 {
						storage = Byte
					}
					name := slot(recurrence{"", storage, v[0], step & storage.mask()})
					if storage == t {
						i.Op, i.Name = OpLoad, name
					} else {
						i.Op, i.X = OpConv, emit(pc, storage, Inst{Op: OpLoad, Name: name})
					}
				}
				changed = true
				continue
			}
		}
		if i.Op == OpLoad && i.Name == l.local.Name {
			liveCounter = true
		}
		i.operands(func(id *int) { needed[*id] = true })
	}
	l.pure = !liveCounter
	return changed
}

func unsignedStorage(t Type) Type {
	switch t {
	case Sbyte:
		return Byte
	case Int:
		return Uint
	case Int24:
		return Uint24
	case Long:
		return Ulong
	case LongLong:
		return UlongLong
	}
	return t
}

func arrayInfo(p *Program, f *Func, name string) (int, bool) {
	for _, objects := range [][]Object{p.Objects, f.Objects} {
		for _, o := range objects {
			if o.Name != name || !o.Array {
				continue
			}
			for _, vars := range [][]Global{p.Globals, f.Locals} {
				for _, v := range vars {
					if v.Name == name {
						return o.Size, v.Volatile
					}
				}
			}
		}
	}
	return 0, false
}
