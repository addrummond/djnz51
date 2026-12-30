package ir

import (
	_ "embed"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/addrummond/djnz51/internal/cpp"
)

func (t Type) real() bool      { return t >= Float24 && t <= LongDouble }
func (t Type) signBit() uint64 { return 1 << (8*t.Width() - 1) }
func (t Type) storage() Type {
	switch t {
	case Float24:
		return Uint24
	case Float:
		return Ulong
	case Double, LongDouble:
		return Uint48
	}
	return t
}

func isFloatLiteral(s string) bool {
	s = strings.ToLower(s)
	return strings.ContainsAny(s, ".p") || !strings.HasPrefix(s, "0x") && strings.Contains(s, "e")
}

// Parse directly at target precision, including the shortened significand
// of subnormals. Decimal literals must not round through binary32 first.
func (p *frontend) realLiteral(at token) (uint64, Type) {
	s := strings.ToLower(at.Text)
	t := Double
	if strings.HasSuffix(s, "f") {
		s = strings.TrimSuffix(s, "f")
		t = Float
	} else if strings.HasSuffix(s, "l") {
		s = strings.TrimSuffix(s, "l")
		t = LongDouble
	}
	if _, err := strconv.ParseFloat(s, 64); err != nil || strings.Contains(s, "_") {
		p.fail(at, "invalid floating literal %q", at.Text)
		return 0, Void
	}
	// Extra precision separates long decimal spellings from midpoints
	// before the single rounding to the target's normal or subnormal grid.
	v, _, err := big.ParseFloat(s, 0, 320+4*uint(len(s)), big.ToNearestEven)
	if err != nil {
		p.fail(at, "invalid floating literal")
		return 0, Void
	}
	return uint64(packReal(v, t)), t
}

// All formats have an eight-bit exponent. Even the widest significand
// fits exactly in a host float64, but its products need up to 80 bits.
func realValue(x int64, t Type) float64 {
	frac := 8*t.Width() - 9
	e := int(uint8(x >> frac))
	m := x & (1<<frac - 1)
	if e == 255 {
		if m != 0 {
			return math.NaN()
		}
		return math.Inf(1 - 2*int(x>>(frac+8)))
	}
	if e != 0 {
		m |= 1 << frac
	} else {
		e = 1
	}
	v := math.Ldexp(float64(m), e-127-frac)
	if x>>(frac+8) != 0 {
		return -v
	}
	return v
}

func packReal(v *big.Float, t Type) int64 {
	frac := 8*t.Width() - 9
	var sign int64
	if v.Signbit() {
		sign = int64(t.signBit())
	}
	if v.Sign() == 0 {
		return sign
	}
	exp := v.MantExp(nil) - 1
	if v.IsInf() || exp > 127 {
		return sign | 255<<frac
	}
	if exp < -127-frac {
		return sign
	}
	exp = max(exp, -126)
	m := new(big.Float).Abs(v)
	m.SetMantExp(m, frac-exp)
	n, _ := m.Uint64()
	m.Sub(m, new(big.Float).SetUint64(n))
	if cmp := m.Cmp(big.NewFloat(0.5)); cmp > 0 || cmp == 0 && n&1 != 0 {
		n++
	}
	// Include the implicit bit in the sum to carry into the exponent.
	return sign | (int64(exp+126)<<frac + int64(n))
}

func realBits(v float64, t Type) int64 {
	if math.IsNaN(v) {
		return int64(t.signBit() - t.signBit()/512)
	}
	return packReal(big.NewFloat(v), t)
}

func realConvert(x int64, from, to Type) int64 {
	if from == to {
		return x
	}
	if !from.real() {
		n := new(big.Float).SetInt64(x)
		if from == UlongLong {
			n.SetUint64(uint64(x))
		}
		return packReal(n, to)
	}
	v := realValue(x, from)
	if to.real() {
		return realBits(v, to)
	}
	if to.Signed() {
		return signedValue(uint64(int64(v)), to)
	}
	return int64(uint64(v) & (to.signBit()*2 - 1))
}
func floatConstant(i Inst, types []Type, x, y int64) int64 {
	t := types[i.X]
	if i.Op == OpConv {
		return realConvert(x, t, types[i.Dst])
	}
	if i.Op == OpXor {
		return x ^ y
	}
	a, b := realValue(x, t), realValue(y, t)
	if t.Width() == 6 && !math.IsNaN(a) && !math.IsNaN(b) && !math.IsInf(a, 0) && !math.IsInf(b, 0) && b != 0 {
		// 320 bits cover the full exponent gap plus both significands.
		// Division also has ample guard bits for a 40-bit divisor.
		u, v := big.NewFloat(a), big.NewFloat(b)
		r := new(big.Float).SetPrec(320)
		switch i.Op {
		case OpAdd:
			return packReal(r.Add(u, v), t)
		case OpSub:
			return packReal(r.Sub(u, v), t)
		case OpMul:
			return packReal(r.Mul(u, v), t)
		case OpDiv:
			return packReal(r.Quo(u, v), t)
		}
	}
	switch i.Op {
	case OpAdd:
		return realBits(a+b, t)
	case OpSub:
		return realBits(a-b, t)
	case OpMul:
		return realBits(a*b, t)
	case OpDiv:
		return realBits(a/b, t)
	}
	if i.Op == OpEq && a == b || i.Op == OpNe && a != b || i.Op == OpLt && a < b || i.Op == OpLe && a <= b || i.Op == OpGt && a > b || i.Op == OpGe && a >= b {
		return 1
	}
	return 0
}

func (f *Func) foldFloatConstants() {
	known := map[int]int64{}
	for pc, i := range f.Code {
		switch i.Op {
		case OpConst:
			known[i.Dst] = signedValue(i.Value, f.Temps[i.Dst])
			continue
		case OpConv, OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpShl, OpShr, OpLt, OpGt, OpLe, OpGe, OpEq, OpNe, OpXor:
		default:
			continue
		}
		x, t := f.Temps[i.X], f.Temps[i.Dst]
		a, ok := known[i.X]
		c, ok2 := known[i.Y]
		if !x.real() && !t.real() {
			// Preserve constant integer subexpressions feeding a cast.
			if ok && (i.Op == OpConv || ok2) {
				if v, msg := constantValue(i, f.Temps, a, c, false); msg == "" {
					known[i.Dst] = v
				}
			}
			continue
		}
		if ok && (i.Op == OpConv || ok2) {
			v := floatConstant(i, f.Temps, a, c)
			known[i.Dst] = v
			f.Code[pc] = Inst{Op: OpConst, Dst: i.Dst, Value: uint64(v) & (t.signBit()*2 - 1), Line: i.Line, Origin: i.Origin}
		}
	}
}

//go:embed runtime/softfloat.h
var softFloat []byte

//go:embed runtime/convert.h
var floatConversion []byte

// Keep source types through parsing and usual arithmetic conversions.
// The integer optimizer sees only bit patterns and ordinary calls. Link
// just the reachable routines, using the same ABI selection as user code.
func (p *Program) lowerFloats() ([]byte, error) {
	var conversions []byte
	used := map[Type]bool{}
	needsGeneralProduct := map[Type]bool{}
	wrappers := map[string]bool{}
	for k := range p.Funcs {
		f := &p.Funcs[k]
		if !slices.ContainsFunc(f.Temps, Type.real) {
			continue
		}
		f.foldFloatConstants()
		f.narrowFloatOps()
		// Only the runtime ABI needs a multiply/divide selector. Keep
		// arithmetic operands in X and Y through all lifetime repairs.
		normalConstant := make([]bool, len(f.Temps))
		var modes constantInsertions
		for pc, i := range f.Code {
			switch i.Op {
			case OpConst:
				if t := f.Temps[i.Dst]; t.real() {
					exp := byte(i.Value >> (t.Width()*8 - 9))
					normalConstant[i.Dst] = exp != 0 && exp != 255
				}
				continue
			case OpConv, OpAdd, OpSub, OpMul, OpDiv, OpLt, OpGt, OpLe, OpGe, OpEq, OpNe:
			default:
				continue
			}
			x, t := f.Temps[i.X], f.Temps[i.Dst]
			if !x.real() && !t.real() {
				continue
			}
			if i.Op == OpConv && x == t {
				continue
			}
			if i.Op == OpConv && x.real() && t.real() && x.Width() == t.Width() {
				continue
			}
			ft := min(Double, max(x, t))
			prefix := fmt.Sprintf("__fp%d_", ft.Width()*8)
			args := []int{i.X, i.Y}
			name := prefix + i.Op.String()
			if i.Op == OpMul || i.Op == OpDiv {
				name = prefix + "product"
				// One helper serves all products of this precision. If every
				// right operand is normal, only the left needs classification.
				// Both arguments are already evaluated in their original order.
				if i.Op == OpMul && normalConstant[i.X] {
					args[0], args[1] = args[1], args[0]
				}
				if !normalConstant[args[1]] {
					needsGeneralProduct[ft] = true
				}
				var divide uint64
				if i.Op == OpDiv {
					divide = 1
				}
				args = append(args, modes.before(f, pc, Byte, divide))
			}
			if i.Op == OpConv {
				args = args[:1]
				name = fmt.Sprintf("__fp_cast_%d_%d", x, t)
				if !wrappers[name] {
					wrappers[name] = true
					code, err := floatWrapper(name, x, t)
					if err != nil {
						return nil, err
					}
					conversions = append(conversions, code...)
				}
			}
			used[ft] = true
			f.Code[pc] = Inst{Op: OpCall, Name: name, Args: args, Dst: i.Dst, Line: i.Line, Origin: i.Origin}
		}
		modes.apply(f)
	}
	var src []byte
	for _, ft := range []Type{Float24, Float, Double} {
		if !used[ft] {
			continue
		}
		code, err := cpp.ProcessSource("<softfloat>", softFloat, []string{
			fmt.Sprintf("FP_BITS=%d", ft.Width()*8),
			defineFlag("NORMAL_RHS", !needsGeneralProduct[ft]),
		}, nil)
		if err != nil {
			return nil, err
		}
		src = append(src, code...)
	}
	return append(src, conversions...), nil
}

func defineFlag(name string, value bool) string {
	if value {
		return name + "=1"
	}
	return name + "=0"
}

func cType(t Type) string {
	return [...]string{"void", "unsigned char", "signed char", "int", "unsigned", "__int24", "unsigned __int24", "long", "unsigned long", "__fp_word48", "long long", "unsigned long long"}[t.storage()]
}

func unsignedWord(width int) string {
	return cType([...]Type{1: Byte, 2: Uint, 3: Uint24, 4: Ulong, 6: Uint48, 8: UlongLong}[width])
}

func floatWrapper(name string, x, t Type) ([]byte, error) {
	width := x.Width()
	if x.real() {
		width = max(width, t.Width())
	}
	return cpp.ProcessSource("<softfloat>", floatConversion, []string{
		"CAST_NAME=" + name, "FROM=" + cType(x), "TO=" + cType(t),
		"UWORD=" + unsignedWord(width),
		fmt.Sprintf("FROM_BITS=%d", x.Width()*8),
		fmt.Sprintf("TO_BITS=%d", t.Width()*8),
		defineFlag("FROM_REAL", x.real()), defineFlag("TO_REAL", t.real()),
		defineFlag("FROM_SIGNED", x.Signed()), defineFlag("TO_SIGNED", t.Signed()),
	}, nil)
}

func (p *Program) floatStorage() {
	// Source-level compatibility checks have finished. Represent floats as
	// unsigned words for storage, loads, parameter passing and sign-bit XOR.
	lower := func(vars []Global, objects []Object) {
		for k := range vars {
			vars[k].Type = vars[k].Type.storage()
		}
		for _, o := range objects {
			for j, t := range o.RecordTypes {
				o.RecordTypes[j] = t.storage()
			}
		}
	}
	lower(p.Globals, p.Objects)
	for k := range p.Funcs {
		f := &p.Funcs[k]
		lower(f.Locals, f.Objects)
		f.Ret = f.Ret.storage()
		for j, t := range f.Params {
			f.Params[j] = t.storage()
		}
		for j, t := range f.Temps {
			f.Temps[j] = t.storage()
		}
	}
}
