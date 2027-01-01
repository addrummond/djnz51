package mcs51

import "github.com/addrummond/djnz51/internal/ir"

// A lane describes one byte of a value that can be read directly from
// storage or materialized as a literal. A mask is applied after the read.
type lane struct {
	name   string
	offset int
	mask   byte
}
type pair [2]lane

func (b lane) zero() bool   { return b.name == "" && b.mask == 0 }
func (b lane) direct() bool { return b.name != "" && b.mask == 255 }

func (b lane) emit(a *Asm, data map[string]int, dest int) {
	switch {
	case b.name == "":
		if dest == 6 || dest == 7 {
			a.emit(opMOVRI, dest, int(b.mask))
		} else {
			a.emit(opMOVDI, dest, int(b.mask))
		}
	case b.direct():
		if dest == 6 || dest == 7 {
			a.emit(opMOVRD, dest, data[b.name]+b.offset)
		} else {
			a.emit(opMOVDD, dest, data[b.name]+b.offset)
		}
	default:
		a.emit(opMOVAD, data[b.name]+b.offset)
		a.emit(opANLI, int(b.mask))
		a.emit(opMOVDA, dest)
	}
}

// Keep track of known zero bytes through promotions, truncations, masks
// and byte-aligned shifts. Addition can concatenate disjoint lanes only
// when no carry can propagate. Require independent sources for a word
// store so the low-byte write cannot destroy a later operand.
func laneTransfer(f ir.Func, e []ir.Inst, sink ir.Inst, volatile map[string]bool) emitter {
	if sink.Op != ir.OpStore && sink.Op != ir.OpRet || sink.X < 0 {
		return nil
	}
	values := map[int]pair{}
	volatileRead := ""
	for _, i := range e {
		x, xok := values[i.X]
		y, yok := values[i.Y]
		var v pair
		switch i.Op {
		case ir.OpLoad:
			if i.Name == sink.Name {
				return nil
			}
			if volatile[i.Name] {
				if volatileRead != "" || f.Temps[i.Dst] != ir.Byte {
					return nil
				}
				volatileRead = i.Name
			}
			for k := range width(f.Temps[i.Dst]) {
				v[k] = lane{i.Name, k, 255}
			}
		case ir.OpConst:
			v = pair{{mask: byte(i.Value)}, {mask: byte(i.Value >> 8)}}
		case ir.OpConv:
			if !xok {
				return nil
			}
			v = x
		case ir.OpAnd:
			if !xok || !yok || y[0].name != "" || y[1].name != "" {
				return nil
			}
			v = x
			for k := range v {
				v[k].mask &= y[k].mask
			}
		case ir.OpShl, ir.OpShr:
			if !xok || !yok || y != (pair{{mask: 8}, {}}) {
				return nil
			}
			if i.Op == ir.OpShl {
				v[1] = x[0]
			} else {
				if f.Temps[i.X] == ir.Int && !x[1].zero() {
					return nil
				}
				v[0] = x[1]
			}
		case ir.OpAdd:
			if !xok || !yok {
				return nil
			}
			for k := range v {
				if x[k].zero() {
					v[k] = y[k]
				} else if y[k].zero() {
					v[k] = x[k]
				} else {
					return nil
				}
			}
		default:
			return nil
		}
		if f.Temps[i.Dst] == ir.Byte {
			v[1] = lane{}
		}
		values[i.Dst] = v
	}
	v, ok := values[sink.X]
	if !ok {
		return nil
	}
	// Never start a volatile destination write before reading the source.
	if volatileRead != "" && v[0].name != volatileRead && (v[1].name != volatileRead || volatile[sink.Name]) {
		return nil
	}
	name, op, size := sink.Name, sink.Op, width(f.Temps[sink.X])
	return func(a *Asm, data map[string]int, _ func(int) string) {
		dst := data[name]
		if op == ir.OpRet {
			dst = 6
		}
		for k := range size {
			v[k].emit(a, data, dst+k)
		}
		if op == ir.OpRet {
			a.emit(opRET)
		}
	}
}

// Compare two promoted bytes or compute the low byte of their sum or difference.
// Operand reversal is only allowed for ordinary nonvolatile objects.
func bytePair(f ir.Func, e []ir.Inst, sink ir.Inst, volatile map[string]bool) emitter {
	if len(e) != 5 && len(e) != 6 {
		return nil
	}
	x, y, wx, wy, op := e[0], e[1], e[2], e[3], e[4]
	for _, v := range []*ir.Inst{&x, &y} {
		if v.Op == ir.OpParam {
			v.Op = ir.OpLoad
			v.Name = paramKey(v.Value)
		}
	}
	if x.Op != ir.OpLoad || y.Op != ir.OpLoad || f.Temps[x.Dst] != ir.Byte || f.Temps[y.Dst] != ir.Byte ||
		wx.Op != ir.OpConv || wx.X != x.Dst || wy.Op != ir.OpConv || wy.X != y.Dst || op.X != wx.Dst || op.Y != wy.Dst {
		return nil
	}
	if len(e) == 6 && sink.Op == ir.OpStore && f.Temps[sink.X] == ir.Byte && e[5].Op == ir.OpConv &&
		e[5].X == op.Dst && e[5].Dst == sink.X &&
		(op.Op == ir.OpAdd || op.Op == ir.OpSub && independentLocal(f, sink.Name)) {
		left, right, dst, subtract := x.Name, y.Name, sink.Name, op.Op == ir.OpSub
		return func(a *Asm, data map[string]int, _ func(int) string) {
			a.emit(opMOVAD, data[left])
			if subtract {
				a.emit(opCLR)
				a.emit(opSUBB, data[right])
			} else {
				a.emit(opADD, data[right])
			}
			a.emit(opMOVDA, data[dst])
		}
	}
	if len(e) != 5 || sink.Op != ir.OpJz || sink.X != op.Dst {
		return nil
	}
	var branch opcode
	switch op.Op {
	case ir.OpEq, ir.OpNe:
		left, right, test, target := x.Name, y.Name, op.Op, sink.Target
		return func(a *Asm, data map[string]int, label func(int) string) {
			a.emit(opMOVAD, data[left])
			a.emit(opXRL, data[right])
			branch := opJZ
			if test == ir.OpEq {
				branch = opJNZ
			}
			a.jump(branch, label(target))
		}
	case ir.OpLt, ir.OpGt:
		branch = opJNC
	case ir.OpLe, ir.OpGe:
		branch = opJC
	default:
		return nil
	}
	if op.Op == ir.OpGt || op.Op == ir.OpLe {
		if volatile[x.Name] || volatile[y.Name] {
			return nil
		}
		x, y = y, x
	}
	left, right, target := x.Name, y.Name, sink.Target
	return func(a *Asm, data map[string]int, label func(int) string) {
		a.emit(opCLR)
		a.emit(opMOVAD, data[left])
		a.emit(opSUBB, data[right])
		a.jump(branch, label(target))
	}
}

// Unsigned word comparisons can branch on the final borrow. Rewriting
// > k as >= k+1 is valid only if the new threshold fits in 16 bits.
func wordImmediate(f ir.Func, e []ir.Inst, sink ir.Inst, volatile map[string]bool, pc int) emitter {
	if len(e) < 3 || len(e) > 4 {
		return nil
	}
	x, c, op := e[0], e[1], e[len(e)-1]
	if x.Op != ir.OpLoad || f.Temps[x.Dst] != ir.Uint || c.Op != ir.OpConst || op.X != x.Dst || op.Dst != sink.X {
		return nil
	}
	if len(e) == 4 {
		if e[2].Op != ir.OpConv || e[2].X != c.Dst || op.Y != e[2].Dst {
			return nil
		}
	} else if op.Y != c.Dst {
		return nil
	}
	if sink.Op == ir.OpStore && sink.Name == x.Name && op.Op == ir.OpAdd && c.Value == 1 && !volatile[x.Name] {
		name := x.Name
		return func(a *Asm, data map[string]int, label func(int) string) {
			addr := data[name]
			done := label(pc) + ".inc"
			a.emit(opINC, addr)
			a.emit(opMOVAD, addr)
			a.jump(opJNZ, done)
			a.emit(opINC, addr+1)
			a.Label(done)
		}
	}
	if sink.Op != ir.OpJz {
		return nil
	}
	if c.Value == 0 && (op.Op == ir.OpEq || op.Op == ir.OpNe || op.Op == ir.OpGt || op.Op == ir.OpLe) ||
		c.Value == 1 && (op.Op == ir.OpGe || op.Op == ir.OpLt) {
		name, test, target := x.Name, op.Op, sink.Target
		return func(a *Asm, data map[string]int, label func(int) string) {
			addr := data[name]
			a.emit(opMOVAD, addr)
			a.emit(opORL, addr+1)
			branch := opJZ
			if test == ir.OpEq || test == ir.OpLe || test == ir.OpLt {
				branch = opJNZ
			}
			a.jump(branch, label(target))
		}
	}
	n := int(c.Value)
	if op.Op == ir.OpGt || op.Op == ir.OpLe {
		n++
	}
	if n > 65535 {
		return nil
	}
	var branch opcode
	switch op.Op {
	case ir.OpGt, ir.OpGe:
		branch = opJC
	case ir.OpLt, ir.OpLe:
		branch = opJNC
	default:
		return nil
	}
	name, target := x.Name, sink.Target
	readLow := volatile[name]
	return func(a *Asm, data map[string]int, label func(int) string) {
		addr := data[name]
		// A page-aligned threshold cannot borrow from the low lane.
		// Volatile loads still have to read both bytes in order.
		if n != 0 && n&255 == 0 {
			if readLow {
				a.emit(opMOVAD, addr)
			}
			a.emit(opMOVAD, addr+1)
			a.emit(opADDI, 256-(n>>8))
			a.jump(inverseBranch(branch), label(target))
			return
		}
		a.emit(opCLR)
		a.emit(opMOVAD, addr)
		a.emit(opSUBBI, n&255)
		a.emit(opMOVAD, addr+1)
		a.emit(opSUBBI, n>>8)
		a.jump(branch, label(target))
	}
}

func narrowRight(f ir.Func, e []ir.Inst, sink ir.Inst, pc int) emitter {
	if len(e) != 4 || sink.Op != ir.OpStore || f.Temps[sink.X] != ir.Byte {
		return nil
	}
	x, c, shift, narrow := e[0], e[1], e[2], e[3]
	if x.Op != ir.OpLoad || f.Temps[x.Dst] != ir.Uint || c.Op != ir.OpConst || c.Value == 0 || c.Value >= 8 ||
		shift.Op != ir.OpShr || shift.X != x.Dst || shift.Y != c.Dst || narrow.Op != ir.OpConv || narrow.X != shift.Dst || narrow.Dst != sink.X {
		return nil
	}
	if shift.FastShift {
		return unrolledShift(pc, x.Name, sink.Name, int(c.Value))
	}
	name, dst, amount := x.Name, sink.Name, int(c.Value)
	return func(a *Asm, data map[string]int, label func(int) string) {
		loop := label(pc) + ".right"
		addr := data[name]
		a.emit(opMOVRD, 6, addr)
		a.emit(opMOVRD, 7, addr+1)
		a.emit(opMOVRI, 0, amount)
		if a.shiftCounts != nil {
			a.shiftCounts[loop] = amount
		}
		a.Label(loop)
		a.emit(opMOVAR, 7)
		// Incoming carry stays in the discarded high byte for up to seven shifts.
		a.emit(opRRC)
		a.emit(opMOVRA, 7)
		a.emit(opMOVAR, 6)
		a.emit(opRRC)
		a.emit(opMOVRA, 6)
		a.jump(opDJNZR0, loop)
		a.emit(opMOVDR, data[dst], 6)
	}
}

// fuseUpdates uses facts from the instruction immediately before a branch.
// Both selections must already be legal direct operations. No incoming
// edge may bypass the update, and the elided reads must be nonvolatile.
func fuseUpdates(f ir.Func, p plan, leaders, shared []bool, volatile map[string]bool) {
	for start := range f.Code {
		update, ok := p.at[start]
		if !ok {
			continue
		}
		if j := f.Code[update.end]; j.Op == ir.OpJz && update.end-start == 5 && j.Target > update.end &&
			(shared == nil || !shared[j.Target]) {
			reuseGuardDifference(f, p, start, update.end, j.Target, volatile)
		}
		next := update.end + 1
		branch, ok := p.at[next]
		if !ok || leaders[next] {
			continue
		}
		u := f.Code[start:next]
		b := f.Code[next : branch.end+1]
		store, test := u[len(u)-1], b[len(b)-1]
		if store.Op != ir.OpStore || test.Op != ir.OpJz || b[0].Op != ir.OpLoad || b[0].Name != store.Name || volatile[store.Name] {
			continue
		}
		// For an unsigned byte sum, sum < either unchanged input iff ADD
		// produced a carry. MOV direct,A leaves that carry intact.
		if len(u) == 7 && u[4].Op == ir.OpAdd && len(b) == 6 && b[4].Op == ir.OpLt &&
			u[0].Op == ir.OpLoad && u[1].Op == ir.OpLoad && b[1].Op == ir.OpLoad &&
			b[1].Name != store.Name && !volatile[b[1].Name] &&
			(b[1].Name == u[0].Name || b[1].Name == u[1].Name) &&
			bytePair(f, u[:6], store, volatile) != nil && bytePair(f, b[:5], test, volatile) != nil {
			branch.emit = func(a *Asm, _ map[string]int, label func(int) string) { a.jump(opJNC, label(test.Target)) }
			p.at[next] = branch
		}
		// A word increment can only produce zero when both bytes wrap.
		// Test the low byte before touching the high byte.
		if len(u) == 5 && len(b) == 5 && u[0].Op == ir.OpLoad && u[0].Name == store.Name &&
			u[3].Op == ir.OpAdd && b[3].Op == ir.OpEq && b[1].Value == 0 &&
			wordImmediate(f, u[:4], store, volatile, start) != nil && wordImmediate(f, b[:4], test, volatile, next) != nil {
			update.emit = func(a *Asm, data map[string]int, label func(int) string) {
				addr := data[store.Name]
				a.emit(opINC, addr)
				a.emit(opMOVAD, addr)
				a.jump(opJNZ, label(test.Target))
				a.emit(opINC, addr+1)
			}
			branch.emit = func(a *Asm, data map[string]int, label func(int) string) {
				a.emit(opMOVAD, data[store.Name]+1)
				a.jump(opJNZ, label(test.Target))
			}
			p.at[start], p.at[next] = update, branch
		}
	}
}

// Feed the low bit of the next byte directly into a logical word shift.
// Only direct, nonvolatile loads may change order. Store high first so
// that an in-place update still reads the original low byte.
func shiftInBit(f ir.Func, e []ir.Inst, sink ir.Inst, volatile map[string]bool) emitter {
	if len(e) != 8 || sink.Op != ir.OpStore || volatile[sink.Name] {
		return nil
	}
	x, one, right, upper := e[0], e[1], e[2], e[3]
	cast, k, left, merge := e[4], e[5], e[6], e[7]
	if x.Op != ir.OpLoad || f.Temps[x.Dst] != ir.Uint || volatile[x.Name] ||
		one.Op != ir.OpConst || one.Value != 1 || right.Op != ir.OpShr || right.X != x.Dst || right.Y != one.Dst ||
		upper.Op != ir.OpLoad || volatile[upper.Name] || f.Temps[upper.Dst] != ir.Byte ||
		cast.Op != ir.OpConv || cast.X != upper.Dst || f.Temps[cast.Dst] != ir.Uint ||
		k.Op != ir.OpConst || k.Value != 15 || left.Op != ir.OpShl || left.X != cast.Dst || left.Y != k.Dst ||
		merge.Op != ir.OpOr || merge.X != right.Dst || merge.Y != left.Dst || sink.X != merge.Dst {
		return nil
	}
	src, hi, dst := x.Name, upper.Name, sink.Name
	return func(a *Asm, data map[string]int, _ func(int) string) {
		a.emit(opMOVAD, data[hi])
		a.emit(opRRC)
		for j := 1; j >= 0; j-- {
			a.emit(opMOVAD, data[src]+j)
			a.emit(opRRC)
			a.emit(opMOVDA, data[dst]+j)
		}
	}
}
