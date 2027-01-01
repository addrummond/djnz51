package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// Recognize x op constant with optional promotion and narrowing.
// The only shared values accepted here are the old or new value of
// an increment or decrement immediately tested by a branch.
func literalUpdate(f ir.Func, pc int, leaders []bool, uses []int, loc map[string]place.Location, vol map[string]bool) (int, emitter) {
	c := f.Code[pc:]
	if len(c) < 4 {
		return 0, nil
	}
	// Slot narrowing can introduce the promotion before the constant.
	x, k, promotion := c[0], c[1], c[2]
	if k.Op == ir.OpConv {
		k, promotion = promotion, k
	}
	if k.Op != ir.OpConst || uses[k.Dst] != 1 {
		return 0, nil
	}
	switch x.Op {
	case ir.OpLoad:
		if loc[x.Name].Space != place.DATA {
			return 0, nil
		}
	case ir.OpParam:
		if f.Temps[x.Dst] != ir.Sbyte {
			return 0, nil
		}
		x.Name = paramKey(x.Value)
	default:
		return 0, nil
	}
	t := f.Temps[x.Dst]
	n := width(t)
	left, j := x.Dst, 2
	if w := promotion; w.Op == ir.OpConv {
		if w.X != left || uses[w.Dst] != 1 || width(f.Temps[w.Dst]) < n {
			return 0, nil
		}
		left = w.Dst
		j++
	}
	if len(c) <= j+1 {
		return 0, nil
	}
	op := c[j]
	switch op.Op {
	case ir.OpAdd, ir.OpSub, ir.OpShr, ir.OpShl, ir.OpLt, ir.OpLe, ir.OpGt, ir.OpGe, ir.OpEq, ir.OpNe:
	default:
		return 0, nil
	}
	if op.X != left || op.Y != k.Dst {
		return 0, nil
	}
	result := op.Dst
	j++
	if w := c[j]; w.Op == ir.OpConv {
		if w.X != result || uses[result] != 1 || len(c) <= j+1 {
			return 0, nil
		}
		result = w.Dst
		j++
	}
	s := c[j]
	if s.X != result {
		return 0, nil
	}
	var emit emitter
	switch {
	case uses[x.Dst]+uses[result] == 3 && k.Value == 1 && s.Op == ir.OpStore && s.Name == x.Name &&
		(op.Op == ir.OpAdd || op.Op == ir.OpSub) && (!vol[x.Name] || t == ir.Byte):
		post := uses[x.Dst] == 2
		test := result
		if post {
			test = x.Dst
		}
		var extra int
		extra, emit = testUpdate(pc+j+1, c[j+1:], uses, t, x.Name, op.Op, test, post)
		j += extra
	case uses[x.Dst] != 1 || uses[result] != 1:
		return 0, nil
	case s.Op == ir.OpJz && t == ir.Sbyte && f.Temps[left] == ir.Int && result == op.Dst && k.Value <= 127:
		emit = signedByteBranch(x.Name, int(k.Value), op.Op, s.Target)
	case s.Op == ir.OpStore && x.Op == ir.OpLoad && !vol[x.Name] && loc[s.Name].Space == place.DATA:
		if op.Op == ir.OpShr && f.Temps[result].IsByte() && left == x.Dst {
			emit = topByteShift(x.Name, s.Name, t, int(k.Value))
		} else if s.Name == x.Name {
			emit = inPlace(pc, x.Name, n, op.Op, f.Temps[op.Dst], k.Value, op.FastShift)
		}
	}
	if emit == nil {
		return 0, nil
	}
	for k := pc + 1; k <= pc+j; k++ {
		if leaders[k] {
			return 0, nil
		}
	}
	return pc + j, emit
}

func inPlace(pc int, name string, n int, op ir.Operation, typ ir.Type, imm uint64, fast bool) emitter {
	switch op {
	case ir.OpShr, ir.OpShl:
		if n != width(typ) && (op != ir.OpShl || n != 1) {
			return nil
		}
		if imm == 0 || imm >= uint64(n*8) {
			return nil
		}
		return func(a *Asm, data map[string]int, label func(int) string) {
			x := data[name]
			emitShift(a, label(pc), op, x, x, -1, n, n, int(imm), op == ir.OpShr && typ.Signed(), fast)
		}
	case ir.OpAdd, ir.OpSub:
		diff := imm
		if op == ir.OpSub {
			diff = -diff
		}
		return func(a *Asm, data map[string]int, label func(int) string) {
			base := data[name]
			done := label(pc) + ".updated"
			if diff == 1 {
				for j := range n {
					a.emit(opINC, base+j)
					if j+1 < n {
						a.emit(opMOVAD, base+j)
						a.jump(opJNZ, done)
					}
				}
				if n > 1 {
					a.Label(done)
				}
				return
			}
			if diff == ^uint64(0) && n <= 2 {
				if n == 2 {
					a.emit(opMOVAD, base)
					a.jump(opJNZ, done)
					a.emit(opDEC, base+1)
					a.Label(done)
				}
				a.emit(opDEC, base)
				return
			}
			instruction := opADDI
			for j := range n {
				b := int(byte(diff >> (8 * j)))
				if instruction == opADDI && b == 0 {
					continue
				}
				a.emit(opMOVAD, base+j)
				a.emit(instruction, b)
				a.emit(opMOVDA, base+j)
				instruction = opADDCI
			}
		}
	}
	return nil
}

// Adding 0xffff to an unsigned word produces carry exactly when the
// original word was nonzero. A byte update can test A after the store.
func testUpdate(pc int, code []ir.Inst, uses []int, t ir.Type, name string, op ir.Operation, id int, post bool) (int, emitter) {
	if len(code) == 0 {
		return 0, nil
	}
	switch t {
	case ir.Byte:
		end := 0
		branch := opJZ
		if code[end].Op != ir.OpJz {
			if len(code) < 4 {
				return 0, nil
			}
			c, promote, cmp := code[0], code[1], code[2]
			if promote.Op == ir.OpConst {
				c, promote = promote, c
			}
			if c.Op != ir.OpConst || c.Value != 0 || uses[c.Dst] != 1 ||
				promote.Op != ir.OpConv || promote.X != id || uses[promote.Dst] != 1 ||
				cmp.Op != ir.OpEq && cmp.Op != ir.OpNe || cmp.X != promote.Dst ||
				cmp.Y != c.Dst || uses[cmp.Dst] != 1 {
				return 0, nil
			}
			if cmp.Op == ir.OpEq {
				branch = opJNZ
			}
			id = cmp.Dst
			end = 3
		}
		if code[end].Op != ir.OpJz || code[end].X != id {
			return 0, nil
		}
		// A zero test skipping a single jump is a nonzero branch.
		// literalUpdate checks that no other edge enters the skipped jump.
		if op == ir.OpSub && !post && branch == opJZ && end+1 < len(code) && code[end].Target == pc+end+2 && code[end+1].Op == ir.OpJmp && code[end+1].Trap() == "" {
			end++
			branch = opJNZ
		}
		return end + 1, func(a *Asm, data map[string]int, label func(int) string) {
			addr := data[name]
			// DJNZ reads and writes DATA once and tests the new byte.
			// Keep port SFRs on the ordinary read path (pin vs latch).
			if op == ir.OpSub && !post && addr < 128 {
				target := label(code[end].Target)
				if branch == opJNZ {
					a.jump(opDJNZ, target, addr)
				} else {
					a.jump(opDJNZ, label(pc+end+1), addr)
					a.jump(opJMP, target)
				}
				return
			}
			a.emit(opMOVAD, addr)
			if op == ir.OpAdd {
				a.emit(opINCA)
			} else {
				a.emit(opADDI, 255)
			}
			a.emit(opMOVDA, addr)
			if post {
				if op == ir.OpSub {
					a.emit(opINCA)
				} else {
					a.emit(opADDI, 255)
				}
			}
			a.jump(branch, label(code[end].Target))
		}
	case ir.Uint:
		if !post || op != ir.OpSub || len(code) < 3 {
			return 0, nil
		}
		c, cmp, b := code[0], code[1], code[2]
		if c.Op != ir.OpConst || c.Value != 0 || uses[c.Dst] != 1 ||
			cmp.Op != ir.OpGt || cmp.X != id || cmp.Y != c.Dst ||
			uses[cmp.Dst] != 1 || b.Op != ir.OpJz || b.X != cmp.Dst {
			return 0, nil
		}
		return 3, func(a *Asm, data map[string]int, label func(int) string) {
			addr := data[name]
			a.emit(opMOVAD, addr)
			a.emit(opADDI, 255)
			a.emit(opMOVDA, addr)
			a.emit(opMOVAD, addr+1)
			a.emit(opADDCI, 255)
			a.emit(opMOVDA, addr+1)
			a.jump(opJNC, label(b.Target))
		}
	}
	return 0, nil
}

// Flipping the sign bit orders signed bytes as unsigned. Adding 128-k
// then produces carry for x >= k. At k == 0, bit 7 directly tests x < 0.
func signedByteBranch(name string, k int, op ir.Operation, target int) emitter {
	if op == ir.OpGt || op == ir.OpLe {
		k++
	}
	if k > 127 {
		return nil
	}
	var branch opcode
	switch op {
	case ir.OpEq:
		branch = opJNZ
	case ir.OpNe:
		branch = opJZ
	case ir.OpLt, ir.OpLe, ir.OpGt, ir.OpGe:
		branch = opJNC
		if (op == ir.OpLt || op == ir.OpLe) != (k == 0) {
			branch = opJC
		}
	default:
		return nil
	}
	return func(a *Asm, data map[string]int, label func(int) string) {
		a.emit(opMOVAD, data[name])
		if op == ir.OpEq || op == ir.OpNe {
			if k != 0 {
				a.emit(opXRLI, k)
			}
		} else if k == 0 {
			a.emit(opMOVCBIT, 0xe7)
			a.nodes[len(a.nodes)-1].bitTest = true
		} else {
			a.emit(opXRLI, 128)
			a.emit(opADDI, 128-k)
		}
		a.jump(branch, label(target))
	}
}

// When the retained byte lies wholly in the top input lane,
// shift just that lane and replicate its sign if necessary.
func topByteShift(src, dst string, t ir.Type, k int) emitter {
	high := width(t) - 1
	count := k - 8*high
	if count < 1 || count > 3 {
		return nil
	}
	return func(a *Asm, data map[string]int, _ func(int) string) {
		a.emit(opMOVAD, data[src]+high)
		for range count {
			if t.Signed() {
				a.emit(opMOVCBIT, 0xe7)
			} else {
				a.emit(opCLR)
			}
			a.emit(opRRC)
		}
		a.emit(opMOVDA, data[dst])
	}
}

// In (x >> 1) | (x & 1), the final rotate leaves the discarded
// bit in carry. Set the low bit before storing the last byte.
func stickyRight(pc int, name string, n int) emitter {
	return func(a *Asm, data map[string]int, label func(int) string) {
		done := label(pc) + ".sticky"
		a.emit(opCLR)
		for k := n - 1; k >= 0; k-- {
			a.emit(opMOVAD, data[name]+k)
			a.emit(opRRC)
			if k == 0 {
				a.jump(opJNC, done)
				a.emit(opORLI, 1)
				a.Label(done)
			}
			a.emit(opMOVDA, data[name]+k)
		}
	}
}
