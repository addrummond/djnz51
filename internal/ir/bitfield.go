package ir

// Consecutive bit-fields occupy a byte or word, from the low bit up.
// The first field's path names the storage unit; other paths are views
// of that same unit. Keep signedness separate from the promoted type.
type bitField struct {
	backing      string
	storage      Type
	width, shift int
	signed       bool
}

type bitPack struct {
	first, used int
}

func (pack *bitPack) append(fields *[]field, f field, width uint64, unnamed bool) bool {
	if f.typ != Int && f.typ != Uint && !f.typ.IsByte() || width > uint64(8*f.typ.Width()) || f.boolean && width > 1 {
		return false
	}
	if width == 0 {
		pack.used = 0
		return unnamed
	}
	if pack.used == 0 || pack.used == 8 || pack.used+int(width) > 16 {
		pack.first = len(*fields)
		pack.used = 0
	}
	f.bits = bitField{width: int(width), shift: pack.used, signed: f.typ.Signed(), backing: f.name, storage: Byte}
	if pack.used != 0 {
		f.bits.backing = (*fields)[pack.first].name
		(*fields)[pack.first].volatile = (*fields)[pack.first].volatile || f.volatile
	}
	if width < 16 {
		f.typ = Int
	}
	pack.used += int(width)
	*fields = append(*fields, f)
	if pack.used > 8 {
		for i := pack.first; i < len(*fields); i++ {
			(*fields)[i].bits.storage = Uint
		}
	}
	return true
}

func (f field) accessType() Type { return f.storageType() }

// storageType is Void for fields sharing a preceding storage unit or a
// flexible member without statically allocated storage.
func (f field) storageType() Type {
	if f.flexible {
		return Void
	}
	if f.bits.width == 0 {
		return f.typ
	}
	if f.name != f.bits.backing {
		return Void
	}
	return f.bits.storage
}

func (b bitField) mask() uint64 { return 1<<b.width - 1 }

func (f field) initialBits(value uint64) uint64 {
	if f.bits.width == 0 {
		return value
	}
	return (value & f.bits.mask()) << f.bits.shift
}

func memberSlot(f field, base string) lvalue {
	l := lvalue{index: -1}
	if f.slot != nil {
		l = *f.slot
	}
	l.name = base + "." + f.name
	l.typ, l.boolean, l.bits = f.typ, f.boolean, f.bits
	l.callbackKey = f.callbackKey
	if f.bits.width != 0 {
		l.name = base + "." + f.bits.backing
		l.snapshot = &bitSnapshot{}
	}
	return l
}

func (l lvalue) backingUnit() lvalue {
	return lvalue{name: l.name, typ: l.bits.storage, index: l.index}
}

// A compound update should read volatile storage only once. If evaluating
// its RHS could change a neighbor, merge into a fresh load instead.
type bitSnapshot struct {
	pc, raw int
}

func (s *bitSnapshot) usable(fn *Func) bool {
	if s == nil || s.pc == 0 || s.pc > len(fn.Code) {
		return false
	}
	for _, i := range fn.Code[s.pc:] {
		switch i.Op {
		case OpAsm, OpCall, OpAStore, OpIndStore, OpStore, OpJmp, OpJz:
			return false
		}
	}
	return true
}

func (p *lowerer) bitOp(x int, op Operation, v uint64, id token) int {
	y := p.value(Uint, Inst{Op: OpConst, Value: v, Line: id.Line})

	return p.binary(op, id, x, y)
}

// Sign-extend via unsigned arithmetic, then convert to the promoted type.
// In particular, an unsigned field narrower than int promotes to signed int.
func (p *lowerer) bitValue(l lvalue, x int, id token) int {
	if l.bits.signed && l.bits.width < 16 {
		sign := uint64(1) << (l.bits.width - 1)
		x = p.bitOp(x, OpXor, sign, id)
		x = p.bitOp(x, OpSub, sign, id)
	}
	return p.convert(x, l.typ, id)
}

func (p *lowerer) loadBits(l lvalue, id token) int {
	raw := p.load(l.backingUnit(), id)
	if l.snapshot != nil {
		*l.snapshot = bitSnapshot{pc: p.pc(), raw: raw}
	}
	x := p.convert(raw, Uint, id)
	if l.bits.shift != 0 {
		x = p.bitOp(x, OpShr, uint64(l.bits.shift), id)
	}
	if l.bits.width+l.bits.shift < 8*l.bits.storage.Width() {
		x = p.bitOp(x, OpAnd, l.bits.mask(), id)
	}
	return p.bitValue(l, x, id)
}

func (p *lowerer) storeBits(l lvalue, x int, id token) int {
	unit := l.backingUnit()
	x = p.convert(x, Uint, id)
	if l.bits.width < 16 {
		x = p.bitOp(x, OpAnd, l.bits.mask(), id)
	}
	merged := x
	if l.bits.shift != 0 {
		merged = p.bitOp(x, OpShl, uint64(l.bits.shift), id)
	}
	if l.bits.width < 8*unit.typ.Width() {
		var old int
		if l.snapshot.usable(p.fn) {
			old = l.snapshot.raw
		} else {
			old = p.load(unit, id)
		}
		old = p.bitOp(old, OpAnd, ^(l.bits.mask()<<l.bits.shift)&0xffff, id)

		merged = p.binary(OpOr, id, old, merged)
	}
	p.store(unit, merged, id)
	return p.bitValue(l, x, id)
}
