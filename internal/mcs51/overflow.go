package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// Recognize widened arithmetic with two consumers: the truncated byte
// and the test whether extending that byte recovers the original value.
// CY reports unsigned addition and subtraction overflow. OV reports
// signed addition and subtraction overflow and a nonzero product high
// byte for unsigned multiplication. Preserve the order of all accesses.
func byteOverflow(f ir.Func, pc int, leaders []bool, uses []int, loc map[string]place.Location) (int, emitter) {
	c := f.Code[pc:]
	if len(c) < 11 || c[7].Op != ir.OpNe || c[8].Op != ir.OpStore {
		return 0, nil
	}
	x, y, wx, wy := c[0], c[1], c[2], c[3]
	op, low, wide, test := c[4], c[5], c[6], c[7]
	dst, flag, sink := c[8], c[9], c[10]
	narrow, full := ir.Sbyte, ir.Int
	switch op.Op {
	case ir.OpAdd, ir.OpSub:
		if f.Temps[op.Dst] == ir.Uint {
			narrow, full = ir.Byte, ir.Uint
		}
	case ir.OpMul:
		narrow, full = ir.Byte, ir.Uint
	default:
		return 0, nil
	}
	for _, i := range []*ir.Inst{&x, &y} {
		if i.Op == ir.OpParam {
			i.Name = paramKey(i.Value)
		} else if i.Op != ir.OpLoad || loc[i.Name].Space != place.DATA {
			return 0, nil
		}
		if f.Temps[i.Dst] != narrow {
			return 0, nil
		}
	}
	conv := func(to, from ir.Inst, t ir.Type) bool {
		return to.Op == ir.OpConv && to.X == from.Dst && f.Temps[to.Dst] == t
	}
	if !conv(wx, x, full) || !conv(wy, y, full) || op.X != wx.Dst || op.Y != wy.Dst ||
		!conv(low, op, narrow) || !conv(wide, low, full) || test.X != op.Dst || test.Y != wide.Dst ||
		dst.X != low.Dst || loc[dst.Name].Space != place.DATA || !conv(flag, test, ir.Byte) || sink.X != flag.Dst {
		return 0, nil
	}
	if sink.Op != ir.OpJz && sink.Op != ir.OpRet && (sink.Op != ir.OpStore || loc[sink.Name].Space != place.DATA) {
		return 0, nil
	}
	for k, i := range c[:11] {
		if k > 0 && leaders[pc+k] {
			return 0, nil
		}
		if k == 8 || k == 10 {
			continue
		}
		count := 1
		if k == 4 || k == 5 {
			count = 2
		}
		if uses[i.Dst] != count {
			return 0, nil
		}
	}
	return pc + 10, func(a *Asm, data map[string]int, label func(int) string) {
		a.emit(opMOVAD, data[x.Name])
		a.Line(y.Line)
		switch op.Op {
		case ir.OpAdd:
			a.emit(opADD, data[y.Name])
		case ir.OpSub:
			a.emit(opCLR)
			a.emit(opSUBB, data[y.Name])
		case ir.OpMul:
			a.emit(opMOVDD, 0xf0, data[y.Name])
			a.emit(opMULAB)
		}
		a.Line(dst.Line)
		a.emit(opMOVDA, data[dst.Name])
		if narrow == ir.Sbyte || op.Op == ir.OpMul {
			a.emit(opMOVCBIT, 0xd2)
		} // PSW.OV
		a.Line(sink.Line)
		if sink.Op == ir.OpJz {
			a.jump(opJNC, label(sink.Target))
			return
		}
		a.emit(opCLR_A)
		a.emit(opRLC)
		if sink.Op == ir.OpRet {
			a.emit(opMOVR6A)
			a.emit(opRET)
		} else {
			a.emit(opMOVDA, data[sink.Name])
		}
	}
}
