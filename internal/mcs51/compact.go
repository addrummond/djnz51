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
	if end, emit := wordOverflow(f, start, leaders, uses, loc, vol); emit != nil {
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
	// Windows are short and usually have only one or two live values.
	// Reject missing inputs immediately, before allocating emitter closures.
	var scratch [16]int
	live := scratch[:0]
	for _, i := range code {
		valid := true
		operands(i, func(id int) {
			for j, v := range live {
				if v == id {
					live[j] = live[len(live)-1]
					live = live[:len(live)-1]
					return
				}
			}
			valid = false
		})
		if !valid {
			return false
		}
		switch i.Op {
		case ir.OpStore, ir.OpAStore, ir.OpRet, ir.OpJz:
		default:
			live = append(live, i.Dst)
		}
	}
	return len(live) == 0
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
	// compact limits the window to twelve definitions. A backwards
	// scan avoids boxing each large instruction in a map on every miss.
	def := func(id int) ir.Inst {
		for j := len(e) - 1; j >= 0; j-- {
			if e[j].Dst == id {
				return e[j]
			}
		}
		return ir.Inst{}
	}
	unconv := func(id int) ir.Inst {
		v := def(id)
		for v.Op == ir.OpConv {
			v = def(v.X)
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
		left, right := def(x.X), def(x.Y)
		if left.Op == ir.OpAnd && right.Op == ir.OpAnd && !f.Temps[x.X].Signed() {
			l, r := def(left.X), def(right.X)
			k, h := def(left.Y), def(right.Y)
			if l.Op == ir.OpLoad && r.Op == ir.OpLoad && !vol[l.Name] && !vol[r.Name] && !l.Volatile && !r.Volatile && l.Atomic == nil && r.Atomic == nil &&
				k.Op == ir.OpConst && h.Op == ir.OpConst && k.Value == h.Value {
				return maskedOrder(l.Name, r.Name, width(f.Temps[x.X]), k.Value, x.Op, s.Target)
			}
		}
	}
	if s.Op == ir.OpStore && x.Op == ir.OpOr && x.Dst == s.X && !vol[s.Name] {
		shift, mask := def(x.X), def(x.Y)
		if shift.Op == ir.OpAnd {
			shift, mask = mask, shift
		}
		if shift.Op == ir.OpShr && mask.Op == ir.OpAnd {
			isOne := func(id int) bool { v := unconv(id); return v.Op == ir.OpConst && v.Value == 1 }
			input := func(id int) bool {
				v := def(id)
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
			width(f.Temps[right.Dst]) > 1 && def(right.Y).Op == ir.OpConst && def(right.Y).Value == 1 {
			if limit := source(unconv(right.X)); limit != "" {
				return func(a *Asm, data map[string]int, label func(int) string) {
					a.emit(opMOVAD, data[limit])
					a.emit(opINCA)
					guardedRemainder(a, label(pc)+".reduced", data[lhs], data[lhs])
				}
			}
		}
		if lhs != "" && left.Dst == e[0].Dst && (rhs != "" || right.Op == ir.OpConst && right.Value <= 255) {
			name, rhsOp, immediate, operation := s.Name, right.Op, right.Value, x.Op
			return func(a *Asm, data map[string]int, _ func(int) string) {
				a.emit(opMOVAD, data[lhs])
				if operation == ir.OpMod && rhsOp == ir.OpConst && immediate != 0 && immediate&(immediate-1) == 0 {
					a.emit(opANLI, int(immediate-1))
					a.emit(opMOVDA, data[name])
					return
				}
				if rhs != "" {
					a.emit(opMOVDD, 0xf0, data[rhs])
				} else {
					a.emit(opMOVDI, 0xf0, int(immediate))
				}
				a.emit(opDIVAB)
				if operation == ir.OpDiv {
					a.emit(opMOVDA, data[name])
				} else {
					a.emit(opMOVDD, data[name], 0xf0)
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
			name, immediate, operation := s.Name, right.Value, x.Op
			return func(a *Asm, data map[string]int, _ func(int) string) {
				a.emit(opMOVAD, data[lhs])
				op := opORL
				if operation == ir.OpXor {
					op = opXRL
				}
				if rhs != "" {
					a.emit(op, data[rhs])
				} else {
					a.emit(instructions[op].immediate, int(byte(immediate)))
				}
				a.emit(opMOVDA, data[name])
			}
		}
	}
	// Comparing a promoted byte with another byte plus a constant
	// requires testing the borrow before comparing the difference.
	if s.Op == ir.OpJz && len(e) == 7 && x.Op == ir.OpEq && source(e[0]) != "" && e[1].Op == ir.OpParam &&
		e[2].Op == ir.OpConst && e[2].Value <= 255 && e[3].Op == ir.OpConv && e[3].X == e[1].Dst &&
		e[4].Op == ir.OpAdd && e[4].X == e[3].Dst && e[4].Y == e[2].Dst &&
		e[5].Op == ir.OpConv && e[5].X == e[0].Dst && x.X == e[5].Dst && x.Y == e[4].Dst {
		target, left, right := s.Target, source(e[0]), source(e[1])
		return func(a *Asm, data map[string]int, label func(int) string) {
			a.emit(opMOVAD, data[left])
			a.emit(opCLR)
			a.emit(opSUBB, data[right])
			a.jump(opJC, label(target))
			a.emit(opXRLI, int(e[2].Value))
			a.jump(opJNZ, label(target))
		}
	}
	if s.Op == ir.OpJz && (len(e) == 3 || len(e) == 4 && e[2].Op == ir.OpConv) && e[0].Op == ir.OpLoad && f.Temps[e[0].Dst] == ir.Ulong && e[1].Op == ir.OpConst && e[1].Value == 0 && x.Op == ir.OpEq && x.X == e[0].Dst && unconv(x.Y).Dst == e[1].Dst {
		target := s.Target
		return func(a *Asm, data map[string]int, label func(int) string) {
			base := data[e[0].Name]
			a.emit(opMOVAD, base)
			for k := 1; k < 4; k++ {
				a.emit(opORL, base+k)
			}
			a.jump(opJNZ, label(target))
		}
	}
	if s.Op == ir.OpStore && len(e) == 6 && e[0].Op == ir.OpLoad && e[0].Name == s.Name && f.Temps[e[0].Dst] == ir.Ulong && e[1].Op == ir.OpConst && e[1].Value == 8 && e[2].Op == ir.OpShl && e[2].X == e[0].Dst && e[2].Y == e[1].Dst && e[3].Op == ir.OpParam && e[4].Op == ir.OpConv && e[4].X == e[3].Dst && x.Op == ir.OpAdd && x.X == e[2].Dst && x.Y == e[4].Dst {
		name, src := s.Name, source(e[3])
		return func(a *Asm, data map[string]int, _ func(int) string) {
			base := data[name]
			for k := 3; k > 0; k-- {
				a.emit(opMOVDD, base+k, base+k-1)
			}
			a.emit(opMOVDD, base, data[src])
		}
	}
	if s.Op == ir.OpJz && (len(e) == 1 && x.Op == ir.OpParam || len(e) == 4 && x.Op == ir.OpEq && e[0].Op == ir.OpParam && e[1].Op == ir.OpConst && e[1].Value < 256 && e[2].Op == ir.OpConv && e[2].X == e[0].Dst && x.X == e[2].Dst && x.Y == e[1].Dst) {
		target, src := s.Target, source(e[0])
		return func(a *Asm, data map[string]int, label func(int) string) {
			a.emit(opMOVAD, data[src])
			if len(e) == 1 {
				a.jump(opJZ, label(target))
			} else {
				a.emit(opXRLI, int(e[1].Value))
				a.jump(opJNZ, label(target))
			}
		}
	}
	if s.Op == ir.OpAStore {
		idx := unconv(s.Y)
		index := source(idx)
		if idx.Op == ir.OpConst && idx.Value <= 255 && x.Op == ir.OpConst {
			name, constant, offset := s.Name, x.Value, idx.Value
			return func(a *Asm, data map[string]int, _ func(int) string) {
				a.emit(opMOVDI, data[name]+int(offset), int(byte(constant)))
			}
		}
		if index == "" || idx.Dst != e[0].Dst {
			return nil
		}
		var value func(*Asm, map[string]int)
		switch {
		case x.Op == ir.OpConst:
			immediate := int(byte(x.Value))
			value = func(a *Asm, _ map[string]int) { a.emit(opMOVAI, immediate) }
		case source(x) != "":
			src := source(x)
			value = func(a *Asm, data map[string]int) { a.emit(opMOVAD, data[src]) }
		case x.Op == ir.OpALoad && source(unconv(x.X)) != "":
			array, subscript := x.Name, source(unconv(x.X))
			value = func(a *Asm, data map[string]int) {
				arrayAddress(a, data[array], data[subscript])
				a.emit(opMOVAAtR0)
			}
		case x.Op == ir.OpAdd && def(x.X).Op == ir.OpConst && def(x.Y).Op == ir.OpMul:
			mul := def(x.Y)
			arg := source(unconv(mul.X))
			if arg == "" || def(mul.Y).Op != ir.OpConst {
				return nil
			}
			factor, bias := int(byte(def(mul.Y).Value)), int(byte(def(x.X).Value))
			value = func(a *Asm, data map[string]int) {
				a.emit(opMOVAD, data[arg])
				a.emit(opMOVDI, 0xf0, factor)
				a.emit(opMULAB)
				a.emit(opADDI, bias)
			}
		default:
			return nil
		}
		name, operation := s.Name, x.Op
		return func(a *Asm, data map[string]int, _ func(int) string) {
			arrayAddress(a, data[name], data[index])
			if operation == ir.OpALoad {
				a.emit(opMOVAR, 0)
				a.emit(opMOVRA, 1)
			}
			value(a, data)
			if operation == ir.OpALoad {
				a.emit(opMOVDD, 0, 1)
			}
			a.emit(opMOVAtR0A)
		}
	}
	if x.Op == ir.OpALoad && source(unconv(x.X)) != "" && (s.Op == ir.OpJz || s.Op == ir.OpStore && f.Temps[s.X] == ir.Byte || s.Op == ir.OpRet && f.Ret == ir.Byte) {
		array, subscript := x.Name, source(unconv(x.X))
		name, target, sink := s.Name, s.Target, s.Op
		return func(a *Asm, data map[string]int, label func(int) string) {
			arrayAddress(a, data[array], data[subscript])
			a.emit(opMOVAAtR0)
			switch sink {
			case ir.OpJz:
				a.jump(opJZ, label(target))
			case ir.OpStore:
				a.emit(opMOVDA, data[name])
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

// For sum = a + b followed by if (sum < a), the high ADDC already
// produced the condition. Keep the store, but skip the comparison.
func wordOverflow(f ir.Func, pc int, leaders []bool, uses []int, loc map[string]place.Location, vol map[string]bool) (int, emitter) {
	c := f.Code[pc:]
	if len(c) < 8 || c[2].Op != ir.OpAdd || c[3].Op != ir.OpStore || c[6].Op != ir.OpLt || c[7].Op != ir.OpJz {
		return 0, nil
	}
	x, y, sum, store := c[0], c[1], c[2], c[3]
	result, operand, test, jump := c[4], c[5], c[6], c[7]
	for j, i := range c[:7] {
		if leaders[pc+j+1] {
			return 0, nil
		}
		if j == 3 {
			continue
		}
		if i.Dst < 0 || uses[i.Dst] != 1 {
			return 0, nil
		}
		if j != 2 && j != 6 && (i.Op != ir.OpLoad || f.Temps[i.Dst] != ir.Uint || loc[i.Name].Space != place.DATA || vol[i.Name]) {
			return 0, nil
		}
	}
	if sum.X != x.Dst || sum.Y != y.Dst || store.X != sum.Dst || result.Name != store.Name ||
		operand.Name == store.Name || operand.Name != x.Name && operand.Name != y.Name ||
		test.X != result.Dst || test.Y != operand.Dst || jump.X != test.Dst {
		return 0, nil
	}
	lhs, rhs, dst, target := x.Name, y.Name, store.Name, jump.Target
	return pc + 7, func(a *Asm, data map[string]int, label func(int) string) {
		for j, op := range []opcode{opADD, opADDC} {
			a.emit(opMOVAD, data[lhs]+j)
			a.emit(op, data[rhs]+j)
			a.emit(opMOVDA, data[dst]+j)
		}
		a.jump(opJNC, label(target))
	}
}
