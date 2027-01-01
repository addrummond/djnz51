package ir

import (
	"cmp"
	"math"
	"strings"

	"github.com/addrummond/djnz51/internal/literal"
)

// Sign-extend narrow signed types. Unsigned long long uses all 64 bits,
// so its comparisons, division and right shift must use uint64.
func signedValue(v uint64, t Type) int64 {
	if t == Sbyte {
		return int64(int8(v))
	}
	if t == Int {
		return int64(int16(v))
	}
	if t == Int24 {
		return int64(int32(v<<8) >> 8)
	}
	if t == Long {
		return int64(int32(v))
	}
	return int64(v)
}

func divisionOverflow(t Type, x, y int64) bool {
	return t.Signed() && y == -1 && x == -1<<(8*t.Width()-1)
}

// With result -1, a jump past the end is the assertion's false exit.
func (p *frontend) evaluateConstant(f *Func, result int, at token) uint64 {
	vals := make([]int64, len(f.Temps))
	var slots map[string]int64
	pc := 0
	for pc < len(f.Code) {
		i := f.Code[pc]
		pc++
		switch i.Op {
		case OpStore, OpLoad:
			if !strings.HasPrefix(i.Name, "@conditional.") {
				p.fail(at, "expected integer constant expression")
				return 0
			}
			if i.Op == OpStore {
				if slots == nil {
					slots = map[string]int64{}
				}
				slots[i.Name] = vals[i.X]
			} else {
				vals[i.Dst] = slots[i.Name]
			}
			continue
		case OpJz, OpJmp:
			if i.Op == OpJmp || vals[i.X] == 0 {
				pc = i.Target
			}
			continue
		case OpConst, OpConv, OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpLt, OpGt, OpLe, OpGe, OpEq, OpNe:
		default:
			p.fail(at, "expected integer constant expression")
			return 0
		}
		x, y := vals[i.X], vals[i.Y]
		v, msg := constantValue(i, f.Temps, x, y, true)
		if msg != "" {
			p.fail(at, "%s", msg)
			return 0
		}
		vals[i.Dst] = v
	}
	if result < 0 {
		if pc == len(f.Code) {
			return 1
		}
		return 0
	}
	return uint64(vals[result]) & (1<<(8*scalarSize(f.Temps[result])) - 1)
}

func (p *frontend) character(t token) (uint64, Type) {
	v, width, ok := literal.Character(t.Text)
	if !ok {
		p.fail(t, "invalid character constant")
	}
	switch width {
	case 2:
		return v, Uint
	case 4:
		return v, Ulong
	}
	return uint64(uint16(v)), Int
}

// Executable expressions wrap at the promoted width, including during
// partial evaluation. C integer constant expressions require representability.
func constantValue(i Inst, temps []Type, x, y int64, required bool) (int64, string) {
	t := temps[i.Dst]
	if i.Op != OpConst && (t.real() || temps[i.X].real()) {
		return floatConstant(i, temps, x, y), ""
	}
	var v int64
	// A signed 64-bit operation can overflow before the target range
	// check. Guard it separately. Unsigned arithmetic wraps at its width.
	const overflow = "signed overflow in constant expression"
	switch i.Op {
	case OpConst:
		v = signedValue(i.Value, t)
	case OpConv:
		v = signedValue(uint64(x), t)
	case OpAdd:
		v = x + y
		if required && t == LongLong && (x^v)&(y^v) < 0 {
			return 0, overflow
		}
	case OpSub:
		v = x - y
		if required && t == LongLong && (x^y)&(x^v) < 0 {
			return 0, overflow
		}
	case OpMul:
		v = x * y
		if required && t == LongLong && x != 0 && (x == -1 && y == math.MinInt64 || v/x != y) {
			return 0, overflow
		}
	case OpDiv, OpMod:
		if y == 0 {
			return 0, "division by zero in constant expression"
		}
		if divisionOverflow(t, x, y) {
			return 0, "signed division overflow in constant expression"
		}
		if !t.Signed() {
			if i.Op == OpDiv {
				v = int64(uint64(x) / uint64(y))
			} else {
				v = int64(uint64(x) % uint64(y))
			}
		} else if i.Op == OpDiv {
			v = x / y
		} else {
			v = x % y
		}
	case OpAnd:
		v = x & y
	case OpOr:
		v = x | y
	case OpXor:
		v = x ^ y
	case OpShl, OpShr:
		if y < 0 || y >= int64(8*scalarSize(t)) {
			return 0, "invalid shift count in constant expression"
		}
		if i.Op == OpShl {
			if t.Signed() && x < 0 {
				return 0, "negative left shift in constant expression"
			}
			v = x << y
			if t.Signed() && v>>y != x {
				return 0, overflow
			}
		} else if !t.Signed() {
			v = int64(uint64(x) >> y)
		} else {
			v = x >> y
		}
	default:
		order := cmp.Compare(x, y)
		if temps[i.X] == UlongLong {
			order = cmp.Compare(uint64(x), uint64(y))
		}
		if i.Op == OpEq && order == 0 || i.Op == OpNe && order != 0 || i.Op == OpLt && order < 0 || i.Op == OpLe && order <= 0 || i.Op == OpGt && order > 0 || i.Op == OpGe && order >= 0 {
			v = 1
		}
	}
	if !t.Signed() {
		v &= 1<<(8*t.Width()) - 1
	} else if narrowed := signedValue(uint64(v), t); narrowed != v {
		if required || i.Op == OpShl {
			return 0, overflow
		}
		v = narrowed
	}
	return v, ""
}

// Unsuffixed decimal literals can only select a signed type. Hexadecimal,
// octal and binary literals also try the unsigned type of each rank.
func integer(t token) (uint64, Type) {
	v, base, suffix, ok := literal.Integer(t.Text)
	if !ok {
		return 0, Void
	}
	switch suffix {
	case "u":
		if v <= 65535 {
			return v, Uint
		}
		fallthrough
	case "ul", "lu":
		if v <= 0xffffffff {
			return v, Ulong
		}
		fallthrough
	case "ull", "llu":
		return v, UlongLong
	case "":
		if v <= 32767 {
			return v, Int
		}
		if base != 10 && v <= 65535 {
			return v, Uint
		}
		fallthrough
	case "l":
		if v <= 2147483647 {
			return v, Long
		}
		if base != 10 && v <= 0xffffffff {
			return v, Ulong
		}
		fallthrough
	case "ll":
		if v <= 1<<63-1 {
			return v, LongLong
		}
		if base != 10 {
			return v, UlongLong
		}
	}
	return 0, Void
}
