package mcs51

import (
	"strings"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// Match promotion before addition. A conversion back to byte before
// the comparison or remainder would change the value 256 to zero.
func byteIncrement(f ir.Func, c []ir.Inst) bool {
	if len(c) != 4 {
		return false
	}
	x, one, promote, sum := c[0], c[1], c[2], c[3]
	return x.Op == ir.OpLoad && f.Temps[x.Dst] == ir.Byte && one.Op == ir.OpConst && one.Value == 1 &&
		promote.Op == ir.OpConv && promote.X == x.Dst && sum.Op == ir.OpAdd && sum.X == promote.Dst && sum.Y == one.Dst
}

// (x+1) % (limit+1) reduces x first. The incremented remainder
// cannot exceed the divisor. XOR tests equality and a second XOR
// restores the incremented value only when they differ.
func incrementRemainder(f ir.Func, e []ir.Inst, store ir.Inst, pc int, vol map[string]bool) emitter {
	if len(e) != 10 || !byteIncrement(f, e[:4]) || !byteIncrement(f, e[4:8]) {
		return nil
	}
	rem, narrow := e[8], e[9]
	if rem.Op != ir.OpMod || rem.X != e[3].Dst || rem.Y != e[7].Dst || narrow.Op != ir.OpConv || narrow.X != rem.Dst || store.X != narrow.Dst {
		return nil
	}
	x, limit := e[0].Name, e[4].Name
	preserve := vol[x]
	return func(a *Asm, data map[string]int, label func(int) string) {
		inc, done := label(pc)+".inc", label(pc)+".done"
		if preserve {
			a.emit(opMOVRD, 1, data[x])
		}
		a.emit(opMOVAD, data[limit])
		a.emit(opADDI, 1)
		a.emit(opMOVRA, 0)
		a.emit(opMOVDA, 0xf0)
		if preserve {
			a.emit(opMOVAR, 1)
		} else {
			a.emit(opMOVAD, data[x])
		}
		// Carry means divisor 256. The low byte of x+1 is the answer.
		a.jump(opJC, inc)
		a.emit(opDIVAB)
		a.emit(opMOVAD, 0xf0)
		a.Label(inc)
		a.emit(opINCA)
		a.emit(opXRLR, 0)
		a.jump(opJZ, done)
		a.emit(opXRLR, 0)
		a.Label(done)
		a.emit(opMOVDA, data[store.Name])
	}
}

// A nonzero branch index identifies a comparison whose result is the
// borrow from left-right, or its inverse.
type borrowTest struct {
	branch      int
	left, right string
	immediate   bool
	value       int
	inverted    bool
}

func matchByteTest(f ir.Func, c []ir.Inst, vol map[string]bool) borrowTest {
	if len(c) < 8 || c[0].Op != ir.OpLoad || f.Temps[c[0].Dst] != ir.Byte {
		return borrowTest{}
	}
	// Identify the comparison before following either branch.
	var branch int
	var limit ir.Inst
	lt, ge := ir.OpLt, ir.OpGe
	switch {
	case c[4].Op == ir.OpJz && c[1].Op == ir.OpConst && c[1].Value <= 255 &&
		c[2].Op == ir.OpConv && c[2].X == c[0].Dst && c[3].X == c[2].Dst && c[3].Y == c[1].Dst:
		branch, limit = 4, c[1]
	case c[5].Op == ir.OpJz && c[1].Op == ir.OpLoad &&
		c[2].Op == ir.OpConv && c[2].X == c[0].Dst && c[3].Op == ir.OpConv && c[3].X == c[1].Dst &&
		c[4].X == c[2].Dst && c[4].Y == c[3].Dst:
		branch, limit = 5, c[1]
	case c[7].Op == ir.OpJz && byteIncrement(f, c[:4]) && c[4].Op == ir.OpLoad &&
		c[5].Op == ir.OpConv && c[5].X == c[4].Dst && c[6].X == c[3].Dst && c[6].Y == c[5].Dst:
		// x+1 <= limit iff x < limit, including at x == 255.
		branch, limit = 7, c[4]
		lt, ge = ir.OpLe, ir.OpGt
	default:
		return borrowTest{}
	}
	cmp, test := c[branch-1], c[branch]
	if test.X != cmp.Dst || limit.Op == ir.OpLoad && f.Temps[limit.Dst] != ir.Byte {
		return borrowTest{}
	}
	left := c[0]
	if branch == 5 && (cmp.Op == ir.OpGt || cmp.Op == ir.OpLe) {
		if vol[left.Name] && vol[limit.Name] {
			return borrowTest{}
		}
		left, limit = limit, left
		lt, ge = ir.OpGt, ir.OpLe
	}
	if cmp.Op != lt && cmp.Op != ge {
		return borrowTest{}
	}
	return borrowTest{branch: branch, left: left.Name, right: limit.Name,
		immediate: limit.Op == ir.OpConst, value: int(limit.Value), inverted: cmp.Op == ge}
}

// Strip the private join store and optional conversion. The final
// byte store discards all upper lanes of the selected expression.
func choiceArm(code []ir.Inst, name string) []ir.Inst {
	s := code[len(code)-1]
	if s.Op != ir.OpStore || s.Name != name || !closed(code) {
		return nil
	}
	code = code[:len(code)-1]
	if code[len(code)-1].Op == ir.OpConv {
		code = code[:len(code)-1]
	}
	return code
}

// Only the two matched branches may enter the interior of the window.
func counterChoice(f ir.Func, pc int, leaders, shared []bool, uses []int, loc map[string]place.Location, vol map[string]bool) (int, emitter) {
	c := f.Code[pc:]
	test := matchByteTest(f, c, vol)
	branch := test.branch
	if branch == 0 {
		return 0, nil
	}
	no := c[branch].Target - pc
	if no < branch+4 || no > branch+8 || no >= len(c) || c[no-1].Op != ir.OpJmp {
		return 0, nil
	}
	join := c[no-1].Target - pc
	if join < no+2 || join > no+6 || join+2 >= len(c) {
		return 0, nil
	}
	load, conv, dst := c[join], c[join+1], c[join+2]
	if load.Op != ir.OpLoad || !strings.HasPrefix(load.Name, "@conditional.") || conv.Op != ir.OpConv || conv.X != load.Dst ||
		f.Temps[conv.Dst] != ir.Byte || dst.Op != ir.OpStore || dst.X != conv.Dst {
		return 0, nil
	}
	for k, i := range c[:join+3] {
		if k > 0 && leaders[pc+k] && (k != no && k != join || shared != nil && shared[pc+k]) {
			return 0, nil
		}
		if i.Atomic != nil || (i.Op == ir.OpLoad || i.Op == ir.OpStore) && loc[i.Name].Space != place.DATA {
			return 0, nil
		}
		if i.Op != ir.OpStore && i.Op != ir.OpJz && i.Op != ir.OpJmp && (i.Dst < 0 || uses[i.Dst] != 1) {
			return 0, nil
		}
	}
	yes, noValue := choiceArm(c[branch+1:no-1], load.Name), choiceArm(c[no:join], load.Name)
	if test.inverted {
		yes, noValue = noValue, yes
	}
	isZero := func(arm []ir.Inst) bool { return len(arm) == 1 && arm[0].Op == ir.OpConst && arm[0].Value == 0 }
	skip := opJNC
	if isZero(yes) {
		yes, noValue = noValue, yes
		skip = opJC
	}
	if !isZero(noValue) {
		return 0, nil
	}
	increment := byteIncrement(f, yes)
	if !increment && !(len(yes) == 1 && yes[0].Op == ir.OpLoad && f.Temps[yes[0].Dst] == ir.Byte) {
		return 0, nil
	}
	source := yes[0].Name
	return pc + join + 2, func(a *Asm, data map[string]int, label func(int) string) {
		done := label(pc) + ".choice"
		a.emit(opMOVAD, data[test.left])
		a.emit(opCLR)
		if test.immediate {
			a.emit(opSUBBI, test.value)
		} else {
			a.emit(opSUBB, data[test.right])
		}
		// CLR A preserves the borrow. Only the selected arm reads
		// the increment operand, even when that read is volatile.
		a.emit(opCLR_A)
		a.jump(skip, done)
		if increment && skip == opJNC {
			a.emit(opADDC, data[source])
		} else {
			a.emit(opMOVAD, data[source])
			if increment {
				a.emit(opINCA)
			}
		}
		a.Label(done)
		a.emit(opMOVDA, data[dst.Name])
	}
}

// Compare x + 1 < limit without a word temporary. Carry rejects 256
// before the subtraction. Only skip a side-effect-free limit read.
func incrementBelow(f ir.Func, e []ir.Inst, jump ir.Inst, vol map[string]bool) emitter {
	if len(e) != 7 || jump.Op != ir.OpJz || !byteIncrement(f, e[:4]) ||
		f.Temps[e[2].Dst] != ir.Int || f.Temps[e[3].Dst] != ir.Int ||
		e[4].Op != ir.OpLoad || f.Temps[e[4].Dst] != ir.Byte || e[4].Volatile || vol[e[4].Name] ||
		e[5].Op != ir.OpConv || e[5].X != e[4].Dst || f.Temps[e[5].Dst] != ir.Int ||
		e[6].Op != ir.OpLt || e[6].X != e[3].Dst || e[6].Y != e[5].Dst || jump.X != e[6].Dst ||
		e[0].Atomic != nil || e[4].Atomic != nil {
		return nil
	}
	x, y, end := e[0].Name, e[4].Name, jump.Target
	return func(a *Asm, data map[string]int, label func(int) string) {
		a.emit(opMOVAD, data[x])
		a.emit(opADDI, 1)
		a.jump(opJC, label(end))
		a.emit(opSUBB, data[y])
		a.jump(opJNC, label(end))
	}
}

// (word + (flag ? k << 8 : 0)) >> n, narrowed to a byte. The low
// lane is unchanged. Select the high-byte contribution in A and merge
// just the bits needed by the result. The original spill holds word.
func biasedShift(f ir.Func, pc int, leaders, shared []bool, uses []int, loc map[string]place.Location, vol map[string]bool) (int, emitter) {
	c := f.Code[pc:]
	if len(c) < 15 || c[0].Op != ir.OpLoad || c[1].Op != ir.OpJz || c[1].X != c[0].Dst || c[1].Target != pc+5 || f.Temps[c[0].Dst] != ir.Byte ||
		c[2].Op != ir.OpConst || c[2].Value&255 != 0 || c[2].Value > 65535 || c[3].Op != ir.OpStore || c[3].X != c[2].Dst ||
		c[4].Op != ir.OpJmp || c[4].Target != pc+7 || c[5].Op != ir.OpConst || c[5].Value != 0 || c[6].Op != ir.OpStore || c[6].X != c[5].Dst ||
		c[7].Op != ir.OpLoad || c[7].Name != c[3].Name || c[7].Name != c[6].Name || !strings.HasPrefix(c[7].Name, "@conditional.") ||
		c[8].Op != ir.OpConv || c[8].X != c[7].Dst || f.Temps[c[8].Dst] != ir.Uint ||
		c[9].Op != ir.OpLoad || !strings.HasPrefix(c[9].Name, "@spill.") || f.Temps[c[9].Dst] != ir.Uint ||
		c[10].Op != ir.OpAdd || c[10].X != c[9].Dst || c[10].Y != c[8].Dst || f.Temps[c[10].Dst] != ir.Uint ||
		c[11].Op != ir.OpConst || c[11].Value < 1 || c[11].Value > 7 ||
		c[12].Op != ir.OpShr || c[12].X != c[10].Dst || c[12].Y != c[11].Dst ||
		c[13].Op != ir.OpConv || c[13].X != c[12].Dst || f.Temps[c[13].Dst] != ir.Byte ||
		c[14].Op != ir.OpStore || c[14].X != c[13].Dst || f.Temps[c[7].Dst] != ir.Int || f.Temps[c[2].Dst] != ir.Int {
		return 0, nil
	}
	for k, i := range c[:15] {
		if k > 0 && leaders[pc+k] && (k != 5 && k != 7 || shared != nil && shared[pc+k]) {
			return 0, nil
		}
		if i.Atomic != nil || (i.Op == ir.OpLoad || i.Op == ir.OpStore) && loc[i.Name].Space != place.DATA {
			return 0, nil
		}
		if i.Op != ir.OpStore && i.Op != ir.OpJz && i.Op != ir.OpJmp && uses[i.Dst] != 1 {
			return 0, nil
		}
	}
	if vol[c[9].Name] || c[9].Volatile {
		return 0, nil
	}
	for k, i := range f.Code {
		if i.Name == c[7].Name && (k < pc+3 || k > pc+7) {
			return 0, nil
		}
	}
	flag, word, dst := c[0].Name, c[9].Name, c[14].Name
	bias, n := int(c[2].Value>>8), int(c[11].Value)
	return pc + 14, func(a *Asm, data map[string]int, label func(int) string) {
		join := label(pc) + ".bias"
		a.emit(opMOVAD, data[flag])
		a.jump(opJZ, join)
		a.emit(opMOVAI, bias)
		a.Label(join)
		a.emit(opADD, data[word]+1)
		a.emit(opXRL, data[word])
		a.emit(opANLI, 1<<n-1)
		a.emit(opXRL, data[word])
		shiftMasked(a, -n, 255)
		a.emit(opMOVDA, data[dst])
	}
}
