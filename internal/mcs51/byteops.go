package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"math/bits"
)

// The ordered comparison of a zero-extended byte with an in-range
// constant can use the carry from adding the negated threshold.
func orderedBranch(f ir.Func, e []ir.Inst, sink ir.Inst) emitter {
	if len(e) != 4 {
		return nil
	}
	load, c, widen, cmp := e[0], e[1], e[2], e[3]
	if load.Op != ir.OpLoad || f.Temps[load.Dst] != ir.Byte || c.Op != ir.OpConst || c.Value > 255 ||
		widen.Op != ir.OpConv || widen.X != load.Dst || cmp.X != widen.Dst || cmp.Y != c.Dst || cmp.Dst != sink.X {
		return nil
	}
	limit := int(c.Value)
	if cmp.Op == ir.OpLe || cmp.Op == ir.OpGt {
		limit++
	}
	if limit < 1 || limit > 255 {
		return nil
	}
	var branch opcode
	switch cmp.Op {
	case ir.OpGe, ir.OpGt:
		branch = opJNC
	case ir.OpLe, ir.OpLt:
		branch = opJC
	default:
		return nil
	}
	name, target := load.Name, sink.Target
	return func(a *Asm, data map[string]int, label func(int) string) {
		a.emit(opMOVAD, data[name])
		a.emit(opADDI, 256-limit)
		a.jump(branch, label(target))
	}
}

// A byte result only needs the low eight bits of a promoted shift.
// For right shifts the input must also be proven zero-extended. Count
// down in R0 so that the parameter registers stay intact.
func leafReturn(e []ir.Inst, result, pc int) emitter {
	if len(e) == 6 {
		x, y, wx, wy, shift, narrow := e[0], e[1], e[2], e[3], e[4], e[5]
		if x.Op != ir.OpParam || y.Op != ir.OpParam || wx.Op != ir.OpConv || wy.Op != ir.OpConv ||
			wx.X != x.Dst || wy.X != y.Dst || (shift.Op != ir.OpShl && shift.Op != ir.OpShr) ||
			shift.X != wx.Dst || shift.Y != wy.Dst || narrow.Op != ir.OpConv || narrow.X != shift.Dst || narrow.Dst != result {
			return nil
		}
		return func(a *Asm, _ map[string]int, label func(int) string) {
			loop, test := label(pc)+".body", label(pc)+".count"
			a.emit(opMOVAR, argReg(int(y.Value)))
			a.emit(opINCA)
			a.emit(opMOVR0A)
			a.emit(opMOVAR, argReg(int(x.Value)))
			a.jump(opSJMP, test)
			a.Label(loop)
			a.emit(opCLR)
			if shift.Op == ir.OpShl {
				a.emit(opRLC)
			} else {
				a.emit(opRRC)
			}
			a.Label(test)
			a.jump(opDJNZR0, loop)
			a.emit(opMOVR6A)
			a.emit(opRET)
		}
	}
	if len(e) == 5 {
		x, c, widen, mask, lookup := e[0], e[1], e[2], e[3], e[4]
		if x.Op != ir.OpParam || c.Op != ir.OpConst || widen.Op != ir.OpConv || widen.X != x.Dst ||
			mask.Op != ir.OpAnd || mask.X != widen.Dst || mask.Y != c.Dst ||
			lookup.Op != ir.OpLookup || lookup.X != mask.Dst || lookup.Dst != result {
			return nil
		}
		return func(a *Asm, _ map[string]int, _ func(int) string) {
			a.emit(opMOVAR, argReg(int(x.Value)))
			a.emit(opANLI, int(byte(c.Value)))
			a.jump(opMOVDPTR, lookup.Name)
			a.emit(opMOVC)
			a.emit(opMOVR6A)
			a.emit(opRET)
		}
	}
	return nil
}

// Direct argument setup is safe when each argument is a byte load or a
// masked byte load and all loads occur in argument order. A nested unary
// call can take the preceding return register as its only argument.
func callStore(f ir.Func, e []ir.Inst, sink ir.Inst) emitter {
	if len(e) == 0 || e[len(e)-1].Op != ir.OpCall || e[len(e)-1].Dst != sink.X {
		return nil
	}
	type input struct {
		name string
		mask byte
	}
	var args []input
	var calls []string
	var ids []int
	for len(e) > 0 && e[0].Op == ir.OpLoad {
		load := e[0]
		if f.Temps[load.Dst] != ir.Byte {
			return nil
		}
		arg := input{load.Name, 255}
		id := load.Dst
		e = e[1:]
		if len(e) >= 4 && e[0].Op == ir.OpConst && e[1].Op == ir.OpConv && e[1].X == id &&
			e[2].Op == ir.OpAnd && e[2].X == e[1].Dst && e[2].Y == e[0].Dst &&
			e[3].Op == ir.OpConv && e[3].X == e[2].Dst && f.Temps[e[3].Dst] == ir.Byte {
			arg.mask = byte(e[0].Value)
			id = e[3].Dst
			e = e[4:]
		}
		args = append(args, arg)
		ids = append(ids, id)
	}
	if len(e) == 0 || len(args) > registerArgs {
		return nil
	}
	for _, call := range e {
		if call.Op != ir.OpCall || len(call.Args) != len(ids) || f.Temps[call.Dst] != ir.Byte {
			return nil
		}
		for j, id := range ids {
			if call.Args[j] != id || f.Temps[id] != ir.Byte {
				return nil
			}
		}
		calls = append(calls, call.Name)
		ids = []int{call.Dst}
	}
	return func(a *Asm, data map[string]int, _ func(int) string) {
		for j, arg := range args {
			if arg.mask == 255 {
				a.emit(opMOVRD, argReg(j), data[arg.name])
			} else {
				a.emit(opMOVAD, data[arg.name])
				a.emit(opANLI, int(arg.mask))
				a.emit(opMOVRA, argReg(j))
			}
		}
		for j, name := range calls {
			if j > 0 {
				a.emit(opMOVRD, argReg(0), 6)
			}
			a.jump(opLCALL, name)
		}
		a.emit(opMOVDR, data[sink.Name], 6)
	}
}

// Adding two promoted unsigned bytes produces exactly nine significant
// bits. ADD leaves bit eight in C, ready for a rotate or a branch.
func carrySum(f ir.Func, e []ir.Inst, sink ir.Inst) emitter {
	if len(e) < 5 || sink.X < 0 {
		return nil
	}
	result := sink.X
	if last := e[len(e)-1]; last.Op == ir.OpConv && last.Dst == result {
		result = last.X
		e = e[:len(e)-1]
	}
	n := len(e)
	sum, k, op := e[n-3], e[n-2], e[n-1]
	if sum.Op != ir.OpAdd || width(f.Temps[sum.Dst]) != 2 || k.Op != ir.OpConst || op.X != sum.Dst || op.Y != k.Dst || op.Dst != result {
		return nil
	}
	shift := 0
	inverse := false
	switch {
	case op.Op == ir.OpShr && k.Value >= 1 && k.Value <= 8:
		shift = int(k.Value)
	case op.Op == ir.OpDiv && k.Value >= 2 && k.Value <= 256 && bits.OnesCount64(k.Value) == 1:
		shift = bits.TrailingZeros64(k.Value)
	case op.Op == ir.OpGt && k.Value == 255 || op.Op == ir.OpGe && k.Value == 256:
	case op.Op == ir.OpLe && k.Value == 255 || op.Op == ir.OpLt && k.Value == 256:
		inverse = true
	default:
		return nil
	}
	if sink.Op == ir.OpJz && shift != 0 && shift != 8 {
		return nil
	}
	// match requires a closed, single-use expression without signed byte
	// conversions. Thus the only two leaves feed ADD, in source read order.
	var inputs [2]ir.Inst
	count := 0
	for _, v := range e[:n-3] {
		if v.Op == ir.OpConv {
			continue
		}
		if count == 2 {
			return nil
		}
		switch v.Op {
		case ir.OpLoad, ir.OpParam:
			if f.Temps[v.Dst] != ir.Byte {
				return nil
			}
			if v.Op == ir.OpParam {
				v.Name = paramKey(v.Value)
			}
		case ir.OpConst:
			if v.Value > 255 {
				return nil
			}
		default:
			return nil
		}
		inputs[count] = v
		count++
	}
	if count != 2 {
		return nil
	}
	x, y := inputs[0], inputs[1]
	if x.Op == ir.OpConst {
		x, y = y, x
	}
	if x.Op == ir.OpConst {
		return nil
	}
	left, right := x.Name, y.Name
	kind, immediate := y.Op, y.Value
	target, sinkOp, name := sink.Target, sink.Op, sink.Name
	ret, typ := f.Ret, f.Temps[sink.X]
	return func(a *Asm, data map[string]int, label func(int) string) {
		a.emit(opMOVAD, data[left])
		if kind == ir.OpConst {
			a.emit(opADDI, int(immediate))
		} else {
			a.emit(opADD, data[right])
		}
		if sinkOp == ir.OpJz {
			branch := opJNC
			if inverse {
				branch = opJC
			}
			a.jump(branch, label(target))
			return
		}
		if shift == 0 || shift == 8 {
			if inverse {
				a.emit(opCPLC)
			}
			a.emit(opCLR_A)
			a.emit(opRLC)
		} else {
			// Rotate the nine-bit C:A pair in the shorter direction. Only
			// the lowest 9-shift bits of the rotated accumulator are wanted.
			for range min(shift, 9-shift) {
				if shift <= 4 {
					a.emit(opRRC)
				} else {
					a.emit(opRLC)
				}
			}
			if shift > 1 {
				a.emit(opANLI, 1<<(9-shift)-1)
			}
		}
		dst := data[name]
		if sinkOp == ir.OpRet {
			dst = resultReg(ret)
		}
		a.emit(opMOVDA, dst)
		if width(typ) == 2 {
			a.emit(opMOVDI, dst+1, 0)
		}
		if sinkOp == ir.OpRet {
			a.emit(opRET)
		}
	}
}

// Compare unsigned fields under a common mask. AND leaves carry alone,
// so mask just the partial lanes inside the borrow chain.
func maskedOrder(x, y string, n int, mask uint64, op ir.Operation, target int) emitter {
	if op == ir.OpGt || op == ir.OpLe {
		x, y = y, x
	}
	jump := opJNC
	if op == ir.OpGe || op == ir.OpLe {
		jump = opJC
	}
	return func(a *Asm, data map[string]int, label func(int) string) {
		a.emit(opCLR)
		for k := range n {
			b := int(byte(mask >> (k * 8)))
			switch b {
			case 0:
				continue
			case 255:
				a.emit(opMOVAD, data[x]+k)
				a.emit(opSUBB, data[y]+k)
			default:
				a.emit(opMOVAD, data[y]+k)
				a.emit(opANLI, b)
				a.emit(opMOVDA, 0xf0)
				a.emit(opMOVAD, data[x]+k)
				a.emit(opANLI, b)
				a.emit(opSUBB, 0xf0)
			}
		}
		a.jump(jump, label(target))
	}
}
