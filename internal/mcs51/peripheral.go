package mcs51

import (
	"math/bits"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// Port reads observe pins, whereas read-modify-write instructions read
// the latch. Keep explicit reads there and on special CPU registers.
func maskUpdate(addr int) bool {
	switch addr {
	case 0x80, 0x90, 0xa0, 0xb0, 0xe0, 0x81, 0xd0:
		return false
	}
	return true
}

// Each result bit is a constant or a function of the source bit at
// position (result index - shift). Evaluating the chain on all zeros
// and all ones captures the four possible functions for every bit.
// Keep the full promoted width until the actual narrowing conversion.
type bitPattern struct {
	name      string
	load      int
	loc       place.Location
	zero, one uint64
	shift     int
}

func (p bitPattern) address(data map[string]int) int {
	if p.loc.Space == place.DATA {
		return data[p.name]
	}
	return p.loc.Address
}

func (p bitPattern) directBit() bool {
	return p.loc.Space.IsBit() || p.loc.Space == place.SFR && p.loc.Address&7 == 0 && p.loc.Address != 0xd0 && p.loc.Address != 0xe0
}

func (p bitPattern) single() bool { return bits.OnesCount64(p.zero^p.one) == 1 }

func matchBitPattern(f ir.Func, defs indexDefs, id int, loc map[string]place.Location) (bitPattern, bool) {
	i := defs.get(id)
	if i.Op == ir.OpLoad {
		p := bitPattern{name: i.Name, load: i.Dst, loc: loc[i.Name], one: 255}
		if p.loc.Space.IsBit() {
			p.one = 1
		}
		return p, true
	}
	if i.Op == ir.OpConst {
		return bitPattern{}, false
	}
	x, y := i.X, i.Y
	var k uint64
	if i.Op != ir.OpConv {
		literal := defs.get(y)
		if literal.Op != ir.OpConst {
			switch i.Op {
			case ir.OpOr, ir.OpAnd, ir.OpXor, ir.OpEq, ir.OpNe, ir.OpSub:
				x, y = y, x
				literal = defs.get(y)
			default:
				return bitPattern{}, false
			}
		}
		if literal.Op != ir.OpConst {
			return bitPattern{}, false
		}
		k = literal.Value
	}
	p, ok := matchBitPattern(f, defs, x, loc)
	if !ok {
		return bitPattern{}, false
	}
	t, src := f.Temps[id], f.Temps[x]
	negative := src.Signed() && p.one|p.zero > uint64(fullBound(src))/2
	switch i.Op {
	case ir.OpConv:
		if negative && width(t) > width(src) {
			return bitPattern{}, false
		}
	case ir.OpAnd:
		p.zero &= k
		p.one &= k
	case ir.OpOr:
		p.zero |= k
		p.one |= k
	case ir.OpXor:
		p.zero ^= k
		p.one ^= k
	case ir.OpDiv, ir.OpShl, ir.OpShr:
		if i.Op == ir.OpDiv {
			if bits.OnesCount64(k) != 1 || t.Signed() && k > uint64(fullBound(t))/2 {
				return bitPattern{}, false
			}
			k = uint64(bits.TrailingZeros64(k))
		}
		if k >= uint64(8*width(t)) || negative {
			return bitPattern{}, false
		}
		if i.Op == ir.OpShl {
			p.shift += int(k)
			p.zero <<= k
			p.one <<= k
		} else {
			p.shift -= int(k)
			p.zero >>= k
			p.one >>= k
		}
	case ir.OpEq, ir.OpNe:
		if !p.single() {
			return bitPattern{}, false
		}
		p.shift -= bits.TrailingZeros64(p.zero ^ p.one)
		test := func(v uint64) uint64 {
			if (v == k) == (i.Op == ir.OpEq) {
				return 1
			}
			return 0
		}
		p.zero, p.one = test(p.zero), test(p.one)
	case ir.OpSub:
		if y != i.X || k != 1 || p.zero|p.one != 1 {
			return bitPattern{}, false
		}
		p.zero, p.one = 1-p.zero, 1-p.one
	default:
		return bitPattern{}, false
	}
	p.zero &= uint64(fullBound(t))
	p.one &= uint64(fullBound(t))
	return p, true
}

// Select only closed expressions with single-use temporaries. A second
// load is permitted for field insertion and complementary shifts.
func peripheralExpr(f ir.Func, pc int, leaders []bool, uses []int, loc map[string]place.Location, vol map[string]bool) (int, emitter) {
	loads := 0
	for end := pc; end < len(f.Code) && end <= pc+16; end++ {
		i := f.Code[end]
		if end > pc && leaders[end] || i.Atomic != nil {
			break
		}
		switch i.Op {
		case ir.OpLoad:
			loads++
			l := loc[i.Name]
			if loads > 2 || f.Temps[i.Dst] != ir.Byte || !l.Space.IsBit() && l.Space != place.SFR && l.Space != place.DATA {
				return 0, nil
			}
		case ir.OpConv, ir.OpConst, ir.OpAnd, ir.OpOr, ir.OpXor, ir.OpEq, ir.OpNe, ir.OpShl, ir.OpShr, ir.OpSub, ir.OpDiv:
		case ir.OpStore, ir.OpJz:
			dst := loc[i.Name]
			if loads == 0 || i.Op == ir.OpStore && (f.Temps[i.X] != ir.Byte || !dst.Space.IsBit() && dst.Space != place.SFR && dst.Space != place.DATA) || !closed(f.Code[pc:end+1]) {
				return 0, nil
			}
			defs := indexDefs(f.Code[pc:end])
			if loads == 2 {
				return end, fieldExpr(f, defs, i, dst, loc, vol)
			}
			p, ok := matchBitPattern(f, defs, i.X, loc)
			if !ok {
				return 0, nil
			}
			return end, p.sink(i, dst)
		default:
			return 0, nil
		}
		if uses[i.Dst] != 1 || f.Temps[i.Dst] == ir.Sbyte {
			break
		}
	}
	return 0, nil
}

func (p bitPattern) sink(s ir.Inst, dst place.Location) emitter {
	if s.Op == ir.OpStore && p.loc.Space == place.SFR && dst == p.loc && maskUpdate(dst.Address) && p.shift == 0 {
		if emit := p.update(); emit != nil {
			return emit
		}
	}
	// A low bit already in the accumulator needs just ANL A,#1.
	if p.single() && (p.zero == 0 || p.one == 0) {
		if s.Op == ir.OpJz || p.zero|p.one == 1 && (dst.Space.IsBit() || p.directBit() || p.shift != 0 || p.zero != 0) {
			return p.bitSink(s, dst)
		}
	}
	if s.Op != ir.OpStore || dst.Space.IsBit() || p.loc.Space.IsBit() {
		return nil
	}
	if p.loc.Space == place.DATA && dst.Space == place.DATA && p.shift == 0 && p.one != 1 {
		return nil
	}
	return func(a *Asm, data map[string]int, _ func(int) string) {
		from, to := p.address(data), data[s.Name]
		if dst.Space == place.SFR {
			to = dst.Address
		}
		if p.shift == 0 && p.zero == 0 && p.one == 255 {
			a.emit(opMOVDD, to, from)
			return
		}
		a.emit(opMOVAD, from)
		p.transform(a)
		a.emit(opMOVDA, to)
	}
}

func (p bitPattern) transform(a *Asm) {
	if p.shift == 0 && p.one == 255 && p.zero != 0 {
		a.emit(opORLI, int(p.zero))
		return
	}
	shiftMasked(a, p.shift, byte(p.zero^p.one))
	if p.zero != 0 {
		a.emit(opXRLI, int(byte(p.zero)))
	}
}

func (p bitPattern) update() emitter {
	var direct, bit opcode
	var mask byte
	switch {
	case p.zero == 0:
		direct, bit, mask = opANLDI, opCLRBIT, ^byte(p.one)
	case p.one == 255:
		direct, bit, mask = opORLDI, opSETBIT, byte(p.zero)
	case p.zero^p.one == 255:
		direct, bit, mask = opXRLDI, opCPLBIT, byte(p.zero)
	default:
		return nil
	}
	addr := p.loc.Address
	return func(a *Asm, _ map[string]int, _ func(int) string) {
		if addr&7 == 0 && bits.OnesCount8(mask) == 1 {
			a.emit(bit, addr+bits.TrailingZeros8(mask))
			return
		}
		imm := mask
		if direct == opANLDI {
			imm = ^mask
		}
		a.emit(direct, addr, int(imm))
	}
}

func (p bitPattern) bitSink(s ir.Inst, dst place.Location) emitter {
	index := bits.TrailingZeros64(p.zero^p.one) - p.shift
	invert := p.zero != 0
	return func(a *Asm, data map[string]int, label func(int) string) {
		bit := p.loc.Address
		if !p.loc.Space.IsBit() {
			if p.directBit() {
				bit += index
			} else {
				a.emit(opMOVAD, p.address(data))
				bit = acc + index
			}
		}
		if s.Op == ir.OpStore && dst.Space.IsBit() && bit == dst.Address && invert && (dst.Space == place.BIT || maskUpdate(bit&^7)) {
			a.emit(opCPLBIT, bit)
			return
		}
		a.emit(opMOVCBIT, bit)
		if s.Op == ir.OpJz {
			branch := opJNC
			if invert {
				branch = opJC
			}
			a.nodes[len(a.nodes)-1].bitTest = true
			a.jump(branch, label(s.Target))
			return
		}
		if invert {
			a.emit(opCPLC)
		}
		if dst.Space.IsBit() {
			a.emit(opMOVBITC, dst.Address)
		} else {
			a.emit(opCLR_A)
			a.emit(opRLC)
			addr := data[s.Name]
			if dst.Space == place.SFR {
				addr = dst.Address
			}
			a.emit(opMOVDA, addr)
		}
	}
}

// A byte assembled from two disjoint fields can keep its first field
// in R0 while computing the second. Preserve the order of both reads.
// Only nonvolatile complementary fields can share a single read.
func fieldExpr(f ir.Func, defs indexDefs, s ir.Inst, dst place.Location, loc map[string]place.Location, vol map[string]bool) emitter {
	if s.Op != ir.OpStore || dst.Space.IsBit() {
		return nil
	}
	root := defs.get(s.X)
	for root.Op == ir.OpConv {
		root = defs.get(root.X)
	}
	if root.Op != ir.OpOr && root.Op != ir.OpXor {
		return nil
	}
	left, ok := matchBitPattern(f, defs, root.X, loc)
	if !ok {
		return nil
	}
	right, ok := matchBitPattern(f, defs, root.Y, loc)
	if !ok || left.zero != 0 || right.zero != 0 || left.loc.Space.IsBit() || right.loc.Space.IsBit() || byte(left.one&right.one) != 0 {
		return nil
	}
	for _, v := range defs {
		if v.Op == ir.OpLoad {
			if v.Dst != left.load {
				left, right = right, left
			}
			break
		}
	}
	combined := left.name == right.name && !vol[left.name] && (left.shift-right.shift)&7 == 0
	if !combined && left.shift == 0 && right.shift == 0 {
		return nil
	}
	return func(a *Asm, data map[string]int, _ func(int) string) {
		a.emit(opMOVAD, left.address(data))
		if combined {
			shiftMasked(a, left.shift, byte(left.one|right.one))
		} else {
			shiftMasked(a, left.shift, byte(left.one))
			a.emit(opMOVRA, 0)
			a.emit(opMOVAD, right.address(data))
			shiftMasked(a, right.shift, byte(right.one))
			a.emit(opORLR, 0)
		}
		to := data[s.Name]
		if dst.Space == place.SFR {
			to = dst.Address
		}
		a.emit(opMOVDA, to)
	}
}

// Until placement, retain a distinct volatile read even if control flow
// simplifies away the jump. Only a selected bit test can discard the
// carry result. Other carry users can depend on it after the branch.
func fuseBitBranches(a *Asm) {
	out := a.nodes[:0]
	for _, n := range a.nodes {
		if (n.op == opJC || n.op == opJNC) && len(out) > 0 {
			test := out[len(out)-1]
			if test.bitTest && test.op == opMOVCBIT {
				if a.multi {
					n.mergeSources(test)
				}
				n.args = test.args
				if n.op == opJC {
					n.op = opJB
				} else {
					n.op = opJNB
				}
				out = out[:len(out)-1]
			}
		}
		out = append(out, n)
	}
	a.nodes = out
}

// A taken JB that alone reaches a clear of the tested RAM bit can
// consume it in one instruction. Exclude SFRs (especially port latches)
// and any other entry to the clear, including fallthrough.
func consumeBits(a *Asm) {
	var removed map[int]bool
	var refs map[string]int
	var labels map[string]int
	for i, n := range a.nodes {
		if n.op != opJB || n.args[0] >= 128 {
			continue
		}
		if refs == nil {
			refs, labels = borrowLabels(), borrowLabels()
			defer releaseLabels(refs)
			defer releaseLabels(labels)
			for j, v := range a.nodes {
				if v.kind == labelNode {
					labels[v.label] = j
				} else if v.label != "" {
					refs[v.label]++
				}
			}
		}
		j, ok := labels[n.label]
		if !ok {
			continue
		}
		start := j
		for start > 0 && a.nodes[start-1].kind == labelNode {
			start--
		}
		if start == 0 {
			continue
		}
		switch a.nodes[start-1].op {
		case opJMP, opSJMP, opLJMP, opRET, opRETI:
		default:
			continue
		}
		incoming := 0
		for j = start; j < len(a.nodes) && a.nodes[j].kind == labelNode; j++ {
			incoming += refs[a.nodes[j].label]
		}
		if incoming != 1 || j == len(a.nodes) || a.nodes[j].op != opCLRBIT || a.nodes[j].args[0] != n.args[0] {
			continue
		}
		if a.multi {
			a.nodes[i].mergeSources(a.nodes[j])
		}
		a.nodes[i].op = opJBC
		if removed == nil {
			removed = map[int]bool{}
		}
		removed[j] = true
	}
	if removed != nil {
		out := a.nodes[:0]
		for i, n := range a.nodes {
			if !removed[i] {
				out = append(out, n)
			}
		}
		a.nodes = out
	}
}
