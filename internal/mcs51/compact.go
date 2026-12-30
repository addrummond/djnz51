package mcs51

import (
	"fmt"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func paramKey(n uint64) string { return fmt.Sprintf("@arg%d", n) }

// Only replace closed, single-use expressions. Interior labels and
// non-direct scalar storage require the ordinary instruction path.
func compact(f ir.Func, start int, leaders []bool, uses []int, loc map[string]place.Location, vol map[string]bool) (int, emitter) {
	if end, emit := conditionalSubtract(f, start, leaders, uses, loc, vol); emit != nil {
		return end, emit
	}
	if end, emit := byteOverflow(f, start, leaders, uses, loc); emit != nil {
		return end, emit
	}
	if end, emit := literalUpdate(f, start, leaders, uses, loc, vol); emit != nil {
		return end, emit
	}
	code := f.Code[start:]
	for k, i := range code {
		if k > 12 || k > 0 && leaders[start+k] {
			break
		}
		switch i.Op {
		case ir.OpLoad, ir.OpStore, ir.OpALoad, ir.OpAStore:
			if i.Op == ir.OpALoad && !f.Temps[i.Dst].IsByte() || i.Op == ir.OpAStore && !f.Temps[i.X].IsByte() {
				return 0, nil
			}
			if loc[i.Name].Space != place.DATA {
				return 0, nil
			}
		case ir.OpParam:
			if f.Temps[i.Dst] != ir.Byte {
				return 0, nil
			}
		case ir.OpJmp, ir.OpCall:
			return 0, nil
		}
		switch i.Op {
		case ir.OpStore, ir.OpAStore, ir.OpJz, ir.OpRet:
			if k == 0 || !closed(code[:k+1]) {
				return 0, nil
			}
			if k == 4 && len(code) >= 9 && i.Op == ir.OpStore && code[2].Op == ir.OpMod {
				if emit := divPair(f, code[:9], start, leaders, uses, vol); emit != nil {
					return start + 8, emit
				}
			}
			if i.Op == ir.OpStore && vol[i.Name] && f.Temps[i.X].Width() > 2 {
				return 0, nil
			}
			return start + k, compactExpr(f, code[:k], i, start, vol)
		default:
			if i.Dst < 0 || uses[i.Dst] != 1 || f.Temps[i.Dst] == ir.Sbyte {
				return 0, nil
			}
		}
	}
	return 0, nil
}

// Each value in the window has exactly one use. All uses must be
// satisfied by definitions in the same window, including the sink.
func closed(code []ir.Inst) bool {
	defined := map[int]bool{}
	valid := true
	for _, i := range code {
		operands(i, func(id int) {
			if !defined[id] {
				valid = false
			}
			delete(defined, id)
		})
		switch i.Op {
		case ir.OpStore, ir.OpAStore, ir.OpRet, ir.OpJz:
		default:
			defined[i.Dst] = true
		}
	}
	return valid && len(defined) == 0
}

// Compute quotient in place, with a one-byte remainder in R1. A divisor
// of at most 128 keeps twice the remainder plus one within a byte.
func divPair(f ir.Func, c []ir.Inst, pc int, leaders []bool, uses []int, vol map[string]bool) emitter {
	for k, i := range c {
		if leaders[pc+k] && k != 0 {
			return nil
		}
		if k != 4 && k != 8 && (i.Dst < 0 || i.Dst >= len(uses) || uses[i.Dst] != 1) {
			return nil
		}
	}
	x, n, r, b, out, y, m, q, dst := c[0], c[1], c[2], c[3], c[4], c[5], c[6], c[7], c[8]
	if x.Op != ir.OpLoad || f.Temps[x.Dst].Signed() || n.Op != ir.OpConst || n.Value == 0 || n.Value > 128 || r.X != x.Dst || r.Y != n.Dst ||
		b.Op != ir.OpConv || b.X != r.Dst || f.Temps[b.Dst] != ir.Byte || out.X != b.Dst ||
		y.Op != ir.OpLoad || y.Name != x.Name || m.Op != ir.OpConst || m.Value != n.Value ||
		q.Op != ir.OpDiv || q.X != y.Dst || q.Y != m.Dst || dst.Op != ir.OpStore || dst.X != q.Dst || dst.Name != x.Name ||
		vol[x.Name] || vol[out.Name] || out.Name == x.Name {
		return nil
	}
	w := width(f.Temps[x.Dst])
	return func(a *Asm, data map[string]int, label func(int) string) {
		addr := data[x.Name]
		loop, next := label(pc)+".divide", label(pc)+".next"
		shiftDividePair(a, loop, next, addr, w, int(n.Value), r.Line, q.Line)
		a.emit(opMOVDR, data[out.Name], 1)
	}
}

func compactExpr(f ir.Func, e []ir.Inst, s ir.Inst, pc int, vol map[string]bool) emitter {
	if emit := comparisonShift(f, e, s, vol); emit != nil {
		return emit
	}
	// Match the complete expression tree, including the evaluation order
	// of memory operations. Index expressions use only their low byte.
	defs := map[int]ir.Inst{}
	for _, i := range e {
		defs[i.Dst] = i
	}
	unconv := func(id int) ir.Inst {
		v := defs[id]
		for v.Op == ir.OpConv {
			v = defs[v.X]
		}
		return v
	}
	source := func(v ir.Inst) string {
		if v.Op == ir.OpParam {
			return paramKey(v.Value)
		}
		if v.Op == ir.OpLoad && f.Temps[v.Dst] == ir.Byte {
			return v.Name
		}
		return ""
	}
	x := unconv(s.X)
	if s.Op == ir.OpJz && x.Dst == s.X && (x.Op == ir.OpLt || x.Op == ir.OpGe || x.Op == ir.OpGt || x.Op == ir.OpLe) {
		left, right := defs[x.X], defs[x.Y]
		if left.Op == ir.OpAnd && right.Op == ir.OpAnd && !f.Temps[x.X].Signed() {
			l, r := defs[left.X], defs[right.X]
			k, h := defs[left.Y], defs[right.Y]
			if l.Op == ir.OpLoad && r.Op == ir.OpLoad && !vol[l.Name] && !vol[r.Name] && !l.Volatile && !r.Volatile && l.Atomic == nil && r.Atomic == nil &&
				k.Op == ir.OpConst && h.Op == ir.OpConst && k.Value == h.Value {
				return maskedOrder(l.Name, r.Name, width(f.Temps[x.X]), k.Value, x.Op, s.Target)
			}
		}
	}
	if s.Op == ir.OpStore && x.Op == ir.OpOr && x.Dst == s.X && !vol[s.Name] {
		shift, mask := defs[x.X], defs[x.Y]
		if shift.Op == ir.OpAnd {
			shift, mask = mask, shift
		}
		if shift.Op == ir.OpShr && mask.Op == ir.OpAnd {
			isOne := func(id int) bool { v := unconv(id); return v.Op == ir.OpConst && v.Value == 1 }
			input := func(id int) bool {
				v := defs[id]
				return v.Op == ir.OpLoad && v.Name == s.Name && !v.Volatile && v.Atomic == nil
			}
			if input(shift.X) && input(mask.X) && isOne(shift.Y) && isOne(mask.Y) && !f.Temps[shift.X].Signed() {
				return stickyRight(pc, s.Name, width(f.Temps[s.X]))
			}
		}
	}
	// Byte operands stay nonnegative under promotion to int. DIV AB
	// leaves the quotient in A and the remainder in B.
	if s.Op == ir.OpStore && f.Temps[s.X] == ir.Byte && (x.Op == ir.OpDiv || x.Op == ir.OpMod) {
		if emit := incrementRemainder(f, e, s, pc, vol); emit != nil {
			return emit
		}
		left, right := unconv(x.X), unconv(x.Y)
		lhs, rhs := source(left), source(right)
		// For v %= limit + 1, v already holds the remainder when
		// the divisor is 256. Only an ordinary destination can skip
		// the read and write on this path.
		if x.Op == ir.OpMod && lhs == s.Name && lhs != "" && !vol[lhs] && right.Op == ir.OpAdd && right.Dst == x.Y &&
			width(f.Temps[right.Dst]) > 1 && defs[right.Y].Op == ir.OpConst && defs[right.Y].Value == 1 {
			if limit := source(unconv(right.X)); limit != "" {
				return func(a *Asm, data map[string]int, label func(int) string) {
					a.emit(opMOVAD, data[limit])
					a.emit(opINCA)
					guardedRemainder(a, label(pc)+".reduced", data[lhs], data[lhs])
				}
			}
		}
		if lhs != "" && left.Dst == e[0].Dst && (rhs != "" || right.Op == ir.OpConst && right.Value <= 255) {
			return func(a *Asm, data map[string]int, _ func(int) string) {
				a.emit(opMOVAD, data[lhs])
				if x.Op == ir.OpMod && right.Op == ir.OpConst && right.Value != 0 && right.Value&(right.Value-1) == 0 {
					a.emit(opANLI, int(right.Value-1))
					a.emit(opMOVDA, data[s.Name])
					return
				}
				if rhs != "" {
					a.emit(opMOVDD, 0xf0, data[rhs])
				} else {
					a.emit(opMOVDI, 0xf0, int(right.Value))
				}
				a.emit(opDIVAB)
				if x.Op == ir.OpDiv {
					a.emit(opMOVDA, data[s.Name])
				} else {
					a.emit(opMOVDD, data[s.Name], 0xf0)
				}
			}
		}
	}
	// A byte assignment discards the high lanes of a bitwise result.
	// Read byte operands in their original order, even when volatile.
	if s.Op == ir.OpStore && f.Temps[s.X] == ir.Byte && (x.Op == ir.OpOr || x.Op == ir.OpXor) {
		left, right := unconv(x.X), unconv(x.Y)
		lhs, rhs := source(left), source(right)
		if lhs != "" && left.Dst == e[0].Dst && (rhs != "" || right.Op == ir.OpConst) {
			return func(a *Asm, data map[string]int, _ func(int) string) {
				a.emit(opMOVAD, data[lhs])
				op := opORL
				if x.Op == ir.OpXor {
					op = opXRL
				}
				if rhs != "" {
					a.emit(op, data[rhs])
				} else {
					a.emit(instructions[op].immediate, int(byte(right.Value)))
				}
				a.emit(opMOVDA, data[s.Name])
			}
		}
	}
	// Comparing a promoted byte with another byte plus a constant
	// requires testing the borrow before comparing the difference.
	if s.Op == ir.OpJz && len(e) == 7 && x.Op == ir.OpEq && source(e[0]) != "" && e[1].Op == ir.OpParam &&
		e[2].Op == ir.OpConst && e[2].Value <= 255 && e[3].Op == ir.OpConv && e[3].X == e[1].Dst &&
		e[4].Op == ir.OpAdd && e[4].X == e[3].Dst && e[4].Y == e[2].Dst &&
		e[5].Op == ir.OpConv && e[5].X == e[0].Dst && x.X == e[5].Dst && x.Y == e[4].Dst {
		return func(a *Asm, data map[string]int, label func(int) string) {
			a.emit(opMOVAD, data[source(e[0])])
			a.emit(opCLR)
			a.emit(opSUBB, data[source(e[1])])
			a.jump(opJC, label(s.Target))
			a.emit(opXRLI, int(e[2].Value))
			a.jump(opJNZ, label(s.Target))
		}
	}
	if s.Op == ir.OpJz && (len(e) == 3 || len(e) == 4 && e[2].Op == ir.OpConv) && e[0].Op == ir.OpLoad && f.Temps[e[0].Dst] == ir.Ulong && e[1].Op == ir.OpConst && e[1].Value == 0 && x.Op == ir.OpEq && x.X == e[0].Dst && unconv(x.Y).Dst == e[1].Dst {
		return func(a *Asm, data map[string]int, label func(int) string) {
			base := data[e[0].Name]
			a.emit(opMOVAD, base)
			for k := 1; k < 4; k++ {
				a.emit(opORL, base+k)
			}
			a.jump(opJNZ, label(s.Target))
		}
	}
	if s.Op == ir.OpStore && len(e) == 6 && e[0].Op == ir.OpLoad && e[0].Name == s.Name && f.Temps[e[0].Dst] == ir.Ulong && e[1].Op == ir.OpConst && e[1].Value == 8 && e[2].Op == ir.OpShl && e[2].X == e[0].Dst && e[2].Y == e[1].Dst && e[3].Op == ir.OpParam && e[4].Op == ir.OpConv && e[4].X == e[3].Dst && x.Op == ir.OpAdd && x.X == e[2].Dst && x.Y == e[4].Dst {
		return func(a *Asm, data map[string]int, _ func(int) string) {
			base := data[s.Name]
			for k := 3; k > 0; k-- {
				a.emit(opMOVDD, base+k, base+k-1)
			}
			a.emit(opMOVDD, base, data[source(e[3])])
		}
	}
	if s.Op == ir.OpJz && (len(e) == 1 && x.Op == ir.OpParam || len(e) == 4 && x.Op == ir.OpEq && e[0].Op == ir.OpParam && e[1].Op == ir.OpConst && e[1].Value < 256 && e[2].Op == ir.OpConv && e[2].X == e[0].Dst && x.X == e[2].Dst && x.Y == e[1].Dst) {
		return func(a *Asm, data map[string]int, label func(int) string) {
			a.emit(opMOVAD, data[source(e[0])])
			if len(e) == 1 {
				a.jump(opJZ, label(s.Target))
			} else {
				a.emit(opXRLI, int(e[1].Value))
				a.jump(opJNZ, label(s.Target))
			}
		}
	}
	if s.Op == ir.OpAStore {
		idx := unconv(s.Y)
		index := source(idx)
		if idx.Op == ir.OpConst && idx.Value <= 255 && x.Op == ir.OpConst {
			return func(a *Asm, data map[string]int, _ func(int) string) {
				a.emit(opMOVDI, data[s.Name]+int(idx.Value), int(byte(x.Value)))
			}
		}
		if index == "" || idx.Dst != e[0].Dst {
			return nil
		}
		var value func(*Asm, map[string]int)
		switch {
		case x.Op == ir.OpConst:
			value = func(a *Asm, _ map[string]int) { a.emit(opMOVAI, int(byte(x.Value))) }
		case source(x) != "":
			value = func(a *Asm, data map[string]int) { a.emit(opMOVAD, data[source(x)]) }
		case x.Op == ir.OpALoad && source(unconv(x.X)) != "":
			value = func(a *Asm, data map[string]int) {
				arrayAddress(a, data[x.Name], data[source(unconv(x.X))])
				a.emit(opMOVAAtR0)
			}
		case x.Op == ir.OpAdd && defs[x.X].Op == ir.OpConst && defs[x.Y].Op == ir.OpMul:
			mul := defs[x.Y]
			arg := source(unconv(mul.X))
			if arg == "" || defs[mul.Y].Op != ir.OpConst {
				return nil
			}
			value = func(a *Asm, data map[string]int) {
				a.emit(opMOVAD, data[arg])
				a.emit(opMOVDI, 0xf0, int(byte(defs[mul.Y].Value)))
				a.emit(opMULAB)
				a.emit(opADDI, int(byte(defs[x.X].Value)))
			}
		default:
			return nil
		}
		return func(a *Asm, data map[string]int, _ func(int) string) {
			arrayAddress(a, data[s.Name], data[index])
			if x.Op == ir.OpALoad {
				a.emit(opMOVAR, 0)
				a.emit(opMOVRA, 1)
			}
			value(a, data)
			if x.Op == ir.OpALoad {
				a.emit(opMOVDD, 0, 1)
			}
			a.emit(opMOVAtR0A)
		}
	}
	if x.Op == ir.OpALoad && source(unconv(x.X)) != "" && (s.Op == ir.OpJz || s.Op == ir.OpStore && f.Temps[s.X] == ir.Byte || s.Op == ir.OpRet && f.Ret == ir.Byte) {
		return func(a *Asm, data map[string]int, label func(int) string) {
			arrayAddress(a, data[x.Name], data[source(unconv(x.X))])
			a.emit(opMOVAAtR0)
			switch s.Op {
			case ir.OpJz:
				a.jump(opJZ, label(s.Target))
			case ir.OpStore:
				a.emit(opMOVDA, data[s.Name])
			case ir.OpRet:
				a.emit(opMOVR6A)
				a.emit(opRET)
			}
		}
	}
	return nil
}
func arrayAddress(a *Asm, base, index int) {
	a.emit(opMOVAD, index)
	a.emit(opADDI, base)
	a.emit(opMOVR0A)
}
