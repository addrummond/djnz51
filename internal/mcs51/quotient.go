package mcs51

import (
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// Shift a comparison bit directly into the low end of an unsigned word.
func shiftInCarry(a *Asm, addr, n int) {
	for k := range n {
		a.emit(opMOVAD, addr+k)
		a.emit(opRLC)
		a.emit(opMOVDA, addr+k)
	}
}

func shiftOne(c []ir.Inst) bool {
	return c[0].Op == ir.OpLoad && c[1].Op == ir.OpConst && c[1].Value == 1 && c[2].Op == ir.OpShl && c[2].X == c[0].Dst && c[2].Y == c[1].Dst
}

// Match q = (q << 1) | (x < y), including a widening conversion of the bit.
func comparisonShift(f ir.Func, e []ir.Inst, s ir.Inst, vol map[string]bool) emitter {
	if s.Op != ir.OpStore || (len(e) != 7 && len(e) != 8) || !shiftOne(e) || s.Name != e[0].Name {
		return nil
	}
	x, y, cmp, join := e[3], e[4], e[5], e[len(e)-1]
	if x.Op != ir.OpLoad || y.Op != ir.OpLoad || cmp.X != x.Dst || cmp.Y != y.Dst ||
		(join.Op != ir.OpOr && join.Op != ir.OpAdd && join.Op != ir.OpXor) || join.X != e[2].Dst || join.Y != e[len(e)-2].Dst || s.X != join.Dst ||
		len(e) == 8 && (e[6].Op != ir.OpConv || e[6].X != cmp.Dst) {
		return nil
	}
	for _, i := range []ir.Inst{e[0], x, y, s} {
		if vol[i.Name] || i.Volatile || i.Atomic != nil {
			return nil
		}
	}
	t, q := f.Temps[x.Dst], f.Temps[e[0].Dst]
	if t.Signed() || t != f.Temps[y.Dst] || q.Signed() || q != f.Temps[join.Dst] {
		return nil
	}
	switch cmp.Op {
	case ir.OpGt, ir.OpLe:
		x, y = y, x
	case ir.OpLt, ir.OpGe:
	default:
		return nil
	}
	left, right, test, name := x.Name, y.Name, cmp.Op, s.Name
	return func(a *Asm, data map[string]int, label func(int) string) {
		a.emit(opCLR)
		for k := range width(t) {
			a.emit(opMOVAD, data[left]+k)
			a.emit(opSUBB, data[right]+k)
		}
		if test == ir.OpGe || test == ir.OpLe {
			a.emit(opCPLC)
		}
		shiftInCarry(a, data[name], width(q))
	}
}

// Recognize if (x >= y) x -= y, optionally bracketed by q <<= 1
// and a conditional q |= 1. Delay the shift only for an independent
// automatic scalar, so a union alias cannot change the comparison.
func conditionalSubtract(f ir.Func, pc int, leaders []bool, uses []int, loc map[string]place.Location, vol map[string]bool) (int, emitter) {
	c := f.Code[pc:]
	if len(c) < 8 || c[0].Op != ir.OpLoad {
		return 0, nil
	}
	digit := len(c) >= 16 && shiftOne(c)
	body := c[:8]
	if digit {
		body = c[4:12]
		c = c[:16]
	} else {
		c = body
	}
	x, y, cmp, branch := body[0], body[1], body[2], body[3]
	l, r, sub, out := body[4], body[5], body[6], body[7]
	if cmp.Op != ir.OpGe || x.Op != ir.OpLoad || y.Op != ir.OpLoad || cmp.X != x.Dst || cmp.Y != y.Dst ||
		branch.Op != ir.OpJz || branch.X != cmp.Dst || branch.Target != pc+len(c) ||
		l.Op != ir.OpLoad || l.Name != x.Name || r.Op != ir.OpLoad || r.Name != y.Name ||
		sub.Op != ir.OpSub || sub.X != l.Dst || sub.Y != r.Dst || out.Op != ir.OpStore || out.X != sub.Dst || out.Name != x.Name {
		return 0, nil
	}
	t := f.Temps[x.Dst]
	if t.Signed() || f.Temps[y.Dst] != t || f.Temps[sub.Dst] != t || !digit && width(t) > 4 {
		return 0, nil
	}
	if digit {
		q := c[0].Name
		if c[3].Op != ir.OpStore || c[3].Name != q || c[3].X != c[2].Dst ||
			c[12].Op != ir.OpLoad || c[12].Name != q || c[13].Op != ir.OpConst || c[13].Value != 1 ||
			c[14].Op != ir.OpOr || c[14].X != c[12].Dst || c[14].Y != c[13].Dst ||
			c[15].Op != ir.OpStore || c[15].Name != q || c[15].X != c[14].Dst ||
			q == x.Name || q == y.Name || f.Temps[c[0].Dst].Signed() ||
			!independentLocal(f, q) {
			return 0, nil
		}
	}
	if !directWindow(c, pc, leaders, uses, loc, vol, -1) {
		return 0, nil
	}
	dstName, srcName := x.Name, y.Name
	var quotient string
	var bytes int
	if digit {
		quotient, bytes = c[0].Name, width(f.Temps[c[0].Dst])
	}
	return pc + len(c) - 1, func(a *Asm, data map[string]int, label func(int) string) {
		skip := label(pc) + ".borrow"
		var dst [8]int
		for k := range width(t) {
			dst[k] = data[dstName] + k
		}
		a.emit(opCLR)
		subtractIfEnough(a, dst[:width(t)], data[srcName], []int{0, 1, 0xf0}, skip)
		a.Label(skip)
		if digit {
			a.emit(opCPLC)
			shiftInCarry(a, data[quotient], bytes)
		}
	}
}

// Enter with carry clear. Save the low bytes until the last SUBB decides
// whether to commit. MOV preserves the borrow for a following quotient bit.
// With insufficient scratch, recompute on success (carry is clear again).
func subtractIfEnough(a *Asm, d []int, y int, tmp []int, skip string) {
	save := len(d)-1 <= len(tmp)
	for k, x := range d {
		a.emit(opMOVAD, x)
		a.emit(opSUBB, y+k)
		if save && k < len(d)-1 {
			a.emit(opMOVDA, tmp[k])
		}
	}
	a.jump(opJC, skip)
	if save {
		a.emit(opMOVDA, d[len(d)-1])
		for k, x := range d[:len(d)-1] {
			a.emit(opMOVDD, x, tmp[k])
		}
	} else {
		for k, x := range d {
			a.emit(opMOVAD, x)
			a.emit(opSUBB, y+k)
			a.emit(opMOVDA, x)
		}
	}
}

func independentLocal(f ir.Func, name string) bool {
	for _, obj := range f.Objects {
		if slices.Contains(obj.Members, name) {
			return false
		}
	}
	return slices.ContainsFunc(f.Locals, func(g ir.Global) bool { return g.Name == name })
}

// The caller verifies the operand wiring and any internal branch to join.
func directWindow(c []ir.Inst, pc int, leaders []bool, uses []int, loc map[string]place.Location, vol map[string]bool, join int) bool {
	for k, i := range c {
		if k != 0 && k != join && leaders[pc+k] || i.Atomic != nil || i.Volatile {
			return false
		}
		if (i.Op == ir.OpLoad || i.Op == ir.OpStore) && (loc[i.Name].Space != place.DATA || vol[i.Name]) {
			return false
		}
		if i.Op != ir.OpJz && i.Op != ir.OpStore && uses[i.Dst] != 1 {
			return false
		}
	}
	return true
}

// if (y & 1) m += x; y >>= 1;
// Shift first so RRC supplies the branch condition. The shift must have
// no other incoming edge, and y must be independent of both addends.
func shiftAndAdd(f ir.Func, pc int, leaders, shared []bool, uses []int, loc map[string]place.Location, vol map[string]bool) (int, emitter) {
	c := f.Code[pc:]
	if len(c) < 12 || c[2].Op != ir.OpAnd || c[3].Op != ir.OpJz || c[3].Target != pc+8 || shared != nil && shared[pc+8] {
		return 0, nil
	}
	c = c[:12]
	y, m, x, add := c[0], c[4], c[5], c[6]
	if y.Op != ir.OpLoad || c[1].Op != ir.OpConst || c[1].Value != 1 || c[2].X != y.Dst || c[2].Y != c[1].Dst || c[3].X != c[2].Dst ||
		m.Op != ir.OpLoad || x.Op != ir.OpLoad || add.Op != ir.OpAdd || add.X != m.Dst || add.Y != x.Dst ||
		c[7].Op != ir.OpStore || c[7].Name != m.Name || c[7].X != add.Dst ||
		c[8].Op != ir.OpLoad || c[8].Name != y.Name || c[9].Op != ir.OpConst || c[9].Value != 1 ||
		c[10].Op != ir.OpShr || c[10].X != c[8].Dst || c[10].Y != c[9].Dst ||
		c[11].Op != ir.OpStore || c[11].Name != y.Name || c[11].X != c[10].Dst ||
		y.Name == x.Name || y.Name == m.Name || f.Temps[y.Dst].Signed() || !independentLocal(f, y.Name) || !independentLocal(f, m.Name) ||
		!directWindow(c, pc, leaders, uses, loc, vol, 8) {
		return 0, nil
	}
	multiplier, product, summand := y.Name, m.Name, x.Name
	ny, nadd := width(f.Temps[y.Dst]), width(f.Temps[add.Dst])
	return pc + 11, func(a *Asm, data map[string]int, label func(int) string) {
		a.emit(opCLR)
		for k := ny - 1; k >= 0; k-- {
			a.emit(opMOVAD, data[multiplier]+k)
			a.emit(opRRC)
			a.emit(opMOVDA, data[multiplier]+k)
		}
		a.jump(opJNC, label(pc+12))
		op := opADD
		for k := range nadd {
			a.emit(opMOVAD, data[product]+k)
			a.emit(op, data[summand]+k)
			a.emit(opMOVDA, data[product]+k)
			op = opADDC
		}
	}
}

// Recognize adjacent quotient and remainder assignments with identical,
// single-use operand trees. The first store must not change a repeated load.
// Bound the search even in long straight-line arithmetic expressions.
func divisionPair(f ir.Func, pc int, leaders []bool, uses []int, loc map[string]place.Location, vol map[string]bool) int {
	c := f.Code
	if pc+5 >= len(c) || c[pc+1].Op != ir.OpStore || c[pc+1].X != c[pc].Dst {
		return 0
	}
	first := c[pc+1].Name
	for j := pc + 2; j < min(len(c)-1, pc+20); j++ {
		switch c[j].Op {
		case ir.OpLoad:
			if c[j].Name == first {
				return 0
			}
		case ir.OpConv, ir.OpConst, ir.OpAdd, ir.OpSub, ir.OpMul, ir.OpAnd, ir.OpOr, ir.OpXor:
		case ir.OpDiv, ir.OpMod:
			start := pc - (j - pc - 2)
			if start < 0 || c[j].Op == c[pc].Op || c[j+1].Op != ir.OpStore || c[j+1].X != c[j].Dst {
				return 0
			}
			// Each temporary must come from the matching earlier
			// instruction in its own half of the window.
			for k := 0; k <= pc-start; k++ {
				a, b := c[start+k], c[pc+2+k]
				if k < pc-start && a.Op != b.Op || a.Name != b.Name || a.Value != b.Value || f.Temps[a.Dst] != f.Temps[b.Dst] {
					return 0
				}
				same := func(x, y int) bool {
					for h := 0; h < k; h++ {
						if c[start+h].Dst == x {
							return c[pc+2+h].Dst == y
						}
					}
					return false
				}
				switch b.Op {
				case ir.OpConst, ir.OpLoad:
				case ir.OpConv:
					if !same(a.X, b.X) {
						return 0
					}
				default:
					if !same(a.X, b.X) || !same(a.Y, b.Y) {
						return 0
					}
				}
			}
			if directWindow(c[start:j+2], start, leaders, uses, loc, vol, -1) && independentLocal(f, first) && independentLocal(f, c[j+1].Name) {
				return j + 1
			}
			return 0
		default:
			return 0
		}
	}
	return 0
}

// Unsigned x/(x|1) is one for odd x and zero for even x. Direct
// loads stay valid only across a write-free interval.
func (p plan) oddDivisor(f ir.Func, pc int) bool {
	i := f.Code[pc]
	if pc < 2 || f.Temps[i.X].Signed() || p.direct[i.X] == "" {
		return false
	}
	or, one := f.Code[pc-1], f.Code[pc-2]
	return or.Op == ir.OpOr && or.Dst == i.Y && p.direct[or.X] == p.direct[i.X] &&
		one.Op == ir.OpConst && one.Value == 1 && one.Dst == or.Y
}

// A comparison of promoted unsigned bytes can feed a rotate directly.
// For a byte cast of a sum or difference, the accumulator already holds
// the wrapped value. Discard arithmetic carry before comparing it.
func byteComparisonShift(f ir.Func, e []ir.Inst, s ir.Inst, vol map[string]bool, guarded bool) emitter {
	if s.Op != ir.OpStore || (len(e) != 10 && len(e) != 15) || !shiftOne(e) || e[0].Name != s.Name ||
		f.Temps[e[0].Dst] != ir.Uint || f.Temps[e[2].Dst] != ir.Uint || s.Volatile || s.Atomic != nil || vol[s.Name] {
		return nil
	}
	for _, i := range e {
		if i.Op == ir.OpLoad && (vol[i.Name] || i.Volatile || i.Atomic != nil) {
			return nil
		}
	}
	x := e[3]
	if x.Op != ir.OpLoad || f.Temps[x.Dst] != ir.Byte {
		return nil
	}
	widen := func(i ir.Inst, src int) bool { return i.Op == ir.OpConv && i.X == src && f.Temps[i.Dst] == ir.Int }
	left := x.Dst
	var rhs string
	var op ir.Operation
	if len(e) == 15 {
		y, calc, cast := e[4], e[7], e[8]
		if y.Op != ir.OpLoad || f.Temps[y.Dst] != ir.Byte || !widen(e[5], x.Dst) || !widen(e[6], y.Dst) ||
			(calc.Op != ir.OpSub && calc.Op != ir.OpAdd) || calc.X != e[5].Dst || calc.Y != e[6].Dst ||
			cast.Op != ir.OpConv || cast.X != calc.Dst || f.Temps[cast.Dst] != ir.Byte {
			return nil
		}
		left, rhs, op = cast.Dst, y.Name, calc.Op
	}
	t := e[len(e)-6:]
	y, cmp, bit, join := t[0], t[3], t[4], t[5]
	if y.Op != ir.OpLoad || f.Temps[y.Dst] != ir.Byte || !widen(t[1], left) || !widen(t[2], y.Dst) ||
		(cmp.Op != ir.OpLt && cmp.Op != ir.OpGe) || cmp.X != t[1].Dst || cmp.Y != t[2].Dst ||
		bit.Op != ir.OpConv || bit.X != cmp.Dst || f.Temps[bit.Dst] != ir.Uint ||
		(join.Op != ir.OpOr && join.Op != ir.OpAdd && join.Op != ir.OpXor) || join.X != e[2].Dst || join.Y != bit.Dst || s.X != join.Dst {
		return nil
	}
	src, limit, invert, dst := x.Name, y.Name, cmp.Op == ir.OpGe, s.Name
	return func(a *Asm, data map[string]int, _ func(int) string) {
		if !guarded {
			a.emit(opMOVAD, data[src])
			switch op {
			case ir.OpSub:
				a.emit(opCLR)
				a.emit(opSUBB, data[rhs])
			case ir.OpAdd:
				a.emit(opADD, data[rhs])
			}
			a.emit(opCLR)
		}
		a.emit(opSUBB, data[limit])
		if invert {
			a.emit(opCPLC)
		}
		shiftInCarry(a, data[dst], 2)
	}
}

// The sole edge into the shift is JNC after comparing x < y. It
// supplies both the wrapped difference in A and a clear carry.
func reuseGuardDifference(f ir.Func, p plan, start, end, target int, vol map[string]bool) {
	next, ok := p.at[target]
	if !ok || next.end-target != 15 {
		return
	}
	switch f.Code[target-1].Op {
	case ir.OpJmp, ir.OpRet:
	default:
		return
	}
	b, e := f.Code[start:end], f.Code[target:next.end]
	if b[4].Op != ir.OpLt || b[0].Op != ir.OpLoad || b[1].Op != ir.OpLoad ||
		b[0].Volatile || b[1].Volatile || b[0].Atomic != nil || b[1].Atomic != nil ||
		e[7].Op != ir.OpSub || b[0].Name != e[3].Name || b[1].Name != e[4].Name {
		return
	}
	branch := bytePair(f, b, f.Code[end], vol)
	if branch == nil {
		return
	}
	if shift := byteComparisonShift(f, e, f.Code[next.end], vol, true); shift != nil {
		p.at[start] = selection{end, branch}
		p.at[target] = selection{next.end, shift}
	}
}
