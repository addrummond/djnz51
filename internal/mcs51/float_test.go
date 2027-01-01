package mcs51

import (
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/place"
	"github.com/addrummond/djnz51/internal/target"
)

type imageMachine struct {
	t   *testing.T
	out Output
	cpu emu.CPU
}

func benchmarkSource(t *testing.T, file string) string {
	t.Helper()
	data, err := cpp.Process("../../benchmarks/"+file, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func buildTestImage(t *testing.T, src string) *imageMachine {
	t.Helper()
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	m := &imageMachine{t: t, out: out}
	for addr, v := range out.Image {
		m.cpu.Code[addr] = v
	}
	t.Logf("%d bytes flash", len(out.Image))
	return m
}
func (m *imageMachine) until(label string) {
	addr, exists := m.out.Map.Code[label]
	if !exists {
		m.t.Fatal(label)
	}
	for range 2000000 {
		if int(m.cpu.PC) == addr {
			return
		}
		if err := m.cpu.Step(); err != nil {
			m.t.Fatal(err)
		}
	}
	m.t.Fatalf("timeout at %x waiting for %s", m.cpu.PC, label)
}
func (m *imageMachine) start() { m.cpu.Reset(); m.until("main") }
func (m *imageMachine) slot(name string) []byte {
	l := m.out.Map.Locations[name]
	if l.Space == place.XDATA {
		return m.cpu.XRAM[l.Address : l.Address+m.out.Map.StorageBytes[name]]
	}
	if l.Space != place.DATA && l.Space != place.IDATA {
		m.t.Fatalf("%s: %v", name, l)
	}
	return m.cpu.IRAM[l.Address : l.Address+m.out.Map.StorageBytes[name]]
}
func (m *imageMachine) write(name string, v uint64) {
	a := m.slot(name)
	for j := range a {
		a[j] = byte(v >> (8 * j))
	}
}
func (m *imageMachine) read(name string) uint64 {
	var v uint64
	for j, b := range m.slot(name) {
		v |= uint64(b) << (8 * j)
	}
	return v
}

// shift counts the low fraction bits to discard from a binary32
// encoding. A negative value means the target adds fraction bits.
const doubleShift = 32 - 48

var floatFormats = []struct {
	typ   string
	shift int
}{
	{"__float24", 8}, {"float", 0}, {"double", doubleShift},
}

// Round to nearest in units of the destination's last place.
func refFloat(v float64, shift int) uint64 {
	if shift == doubleShift {
		return refDouble(big.NewFloat(v))
	}
	if shift == 0 {
		return uint64(math.Float32bits(float32(v)))
	}
	_, exp := math.Frexp(v)
	unit := math.Ldexp(1, max(-141, exp-16))
	return uint64(math.Float32bits(float32(math.RoundToEven(v/unit)*unit)) >> 8)
}
func decodeFloat(v uint64, shift int) float64 {
	if shift == doubleShift {
		// Expand the binary32 exponent and the extra two fraction bytes.
		h := float64(math.Float32frombits(uint32(v >> 16)))
		if v&65535 == 0 || math.IsInf(h, 0) || math.IsNaN(h) {
			if math.IsInf(h, 0) && v&65535 != 0 {
				return math.NaN()
			}
			return h
		}
		delta := math.Ldexp(float64(v&65535), max(1, int(v>>39)&255)-127-39)
		return h + math.Copysign(delta, h)
	}
	return float64(math.Float32frombits(uint32(v) << shift))
}

func TestFloatTemperature(t *testing.T) {
	for _, file := range []string{"temperature", "filter"} {
		data := benchmarkSource(t, file+".c")
		for _, format := range floatFormats {
			typ, shift := format.typ, format.shift
			t.Run(fmt.Sprintf("%s%d", file, 32-shift), func(t *testing.T) {
				src := strings.ReplaceAll(data, "__float24", typ)
				m := buildTestImage(t, src)
				for addr := range m.out.Image {
					if addr >= 2048 {
						t.Fatal("exceeds 2 KiB")
					}
				}
				if file == "filter" {
					m.start()
					slot := m.out.Map.Locations["filtered"].Address
					count := 0
					m.cpu.OnWrite = func(addr, value byte) {
						if int(addr) >= slot && int(addr) < slot+4-shift/8 {
							count++
						}
					}
					rnd := func(x float64) float64 { return decodeFloat(refFloat(x, shift), shift) }
					prev := 0.0
					for _, sample := range []uint64{500, 1000, 0, 10, 180, 128, 432, 1023} {
						count = 0
						m.write("sample", sample)
						for i := 0; i < 50000 && count < 4-shift/8; i++ {
							if err := m.cpu.Step(); err != nil {
								t.Fatal(err)
							}
						}
						prev = rnd(prev + rnd(rnd(0.1)*rnd(float64(sample)-prev)))
						if got := decodeFloat(m.read("filtered"), shift); got != prev {
							t.Fatalf("input %d got %g want %g", sample, got, prev)
						}
					}
					return
				}
				var low, high uint64 = ^uint64(0), 0
				var maxError float64
				for i := range 1024 {
					m.start()
					m.write("adc", uint64(i))
					start := m.cpu.Cycles
					m.until("@halt")
					cycles := m.cpu.Cycles - start
					low, high = min(low, cycles), max(high, cycles)
					maxError = max(maxError, math.Abs(decodeFloat(m.read("celsius"), shift)-(float64(i)*330/1024-50)))
					want := refFloat(decodeFloat(refFloat(float64(i)*330/1024, shift), shift)-50, shift)
					if got := m.read("celsius"); got != want {
						t.Fatalf("adc=%d got %x want %x", i, got, want)
					}
				}
				t.Logf("main: %d..%d machine cycles, maximum absolute error %g C", low, high, maxError)
			})
		}
	}
}

func TestFloatArithmetic(t *testing.T) {
	for _, format := range floatFormats {
		typ, shift := format.typ, format.shift
		t.Run(typ, func(t *testing.T) {
			m := buildTestImage(t, "volatile "+typ+" a,b,sum,diff,prod,quot; volatile unsigned char flags; void main(void){sum=a+b;diff=a-b;prod=a*b;quot=a/b;flags=(a<b)|((a==b)<<1)|((a>=b)<<2)|((a!=b)<<3)|((!a)<<4);}")
			r := rand.New(rand.NewSource(51))
			edge := []uint32{0, 0x80000000, 0x7f800000, 0xff800000, 0x7fc00000, 0x7f7fffff, 0xff7fffff, 0x800000, 0x7fffff, 1, 256, 0x80000100, 0x3f800000, 0xbf800000, 0x3f000000, 0x40000000}
			cases := 1200
			if os.Getenv("DJNZ51_FLOAT_STRESS") != "" {
				cases = 50000
			}
			for n := range len(edge)*len(edge) + cases {
				x, y := r.Uint32(), r.Uint32()
				if n < len(edge)*len(edge) {
					x, y = edge[n/len(edge)], edge[n%len(edge)]
				}
				xx, yy := uint64(x>>max(0, shift)), uint64(y>>max(0, shift))
				if shift == doubleShift {
					xx, yy = xx<<16, yy<<16
					if n >= len(edge)*len(edge) {
						xx |= uint64(r.Uint32() & 65535)
						yy |= uint64(r.Uint32() & 65535)
					}
				}
				a, b := decodeFloat(xx, shift), decodeFloat(yy, shift)
				m.start()
				m.write("a", xx)
				m.write("b", yy)
				m.until("@halt")
				for name, v := range map[string]float64{"sum": a + b, "diff": a - b, "prod": a * b, "quot": a / b} {
					got := m.read(name)
					var want uint64
					if shift == doubleShift && !math.IsNaN(v) && !math.IsInf(v, 0) && !math.IsInf(a, 0) && !math.IsInf(b, 0) {
						u, w := big.NewFloat(a), big.NewFloat(b)
						z := new(big.Float).SetPrec(384)
						switch name {
						case "sum":
							z.Add(u, w)
						case "diff":
							z.Sub(u, w)
						case "prod":
							z.Mul(u, w)
						case "quot":
							z.Quo(u, w)
						}
						want = refDouble(z)
					} else if !math.IsNaN(v) {
						want = refFloat(v, shift)
					} else {
						want = ^uint64(0)
					}
					if got != want && !(math.IsNaN(v) && math.IsNaN(decodeFloat(got, shift))) {
						t.Fatalf("%s(%x,%x) got %x want %x (%g, %g)", name, xx, yy, got, want, a, b)
					}
				}
				var flags uint64
				for k, v := range []bool{a < b, a == b, a >= b, a != b, a == 0} {
					if v {
						flags |= 1 << k
					}
				}
				if m.read("flags") != flags {
					t.Fatalf("flags(%x,%x) got %x want %x", xx, yy, m.read("flags"), flags)
				}
			}
		})
	}
}

func TestFloatCasts(t *testing.T) {
	for _, format := range floatFormats {
		typ, shift := format.typ, format.shift
		for _, integer := range []string{"signed char", "unsigned char", "int", "unsigned", "__int24", "unsigned __int24", "long", "unsigned long", "long long", "unsigned long long"} {
			t.Run(typ+"/"+integer, func(t *testing.T) {
				m := buildTestImage(t, fmt.Sprintf("volatile %s a,c;volatile %s b,d;void main(void){b=a;c=d;}", integer, typ))
				bits := len(m.slot("a")) * 8
				signed := !strings.HasPrefix(integer, "unsigned")
				mask := uint64(1)<<bits - 1
				rng := rand.New(rand.NewSource(42))
				for i := range 64 {
					x := rng.Uint64() & mask
					if i < 4 {
						x = []uint64{0, 1, mask, 1 << (bits - 1)}[i]
					}
					v := float64(x)
					if signed {
						v = float64(int64(x<<(64-bits)) >> (64 - bits))
					}
					f := refFloat(v*0.75, shift)
					m.start()
					m.write("a", x)
					m.write("d", f)
					m.until("@halt")
					expected := refFloat(v, shift)
					if shift == doubleShift {
						exact := new(big.Float).SetUint64(x)
						if signed {
							exact.SetInt64(int64(x<<(64-bits)) >> (64 - bits))
						}
						expected = refDouble(exact)
					}
					if got, want := m.read("b"), expected; got != want {
						t.Fatalf("%g => %x want %x", v, got, want)
					}
					want := uint64(decodeFloat(f, shift))
					if signed {
						want = uint64(int64(decodeFloat(f, shift)))
					}
					if got := m.read("c"); got != want&mask {
						t.Fatalf("%g => %x want %x", decodeFloat(f, shift), got, want)
					}
				}
			})
		}
	}
}

func mathBuild(t *testing.T, src string) *imageMachine {
	t.Helper()
	path := filepath.Join(t.TempDir(), "math.c")
	if err := os.WriteFile(path, []byte("#include <tgmath.h>\n"+src), 0600); err != nil {
		t.Fatal(err)
	}
	pp, err := cpp.Process(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return buildTestImage(t, string(pp))
}

// Preserve the sign of zero and reject spurious infinities even when
// the relative error comparison would otherwise accept them.
func mathClose(got, want float64) bool {
	if got == want {
		return math.Signbit(got) == math.Signbit(want)
	}
	if math.IsNaN(want) {
		return math.IsNaN(got)
	}
	return !math.IsInf(want, 0) && math.Abs(got-want) <= 5e-6*math.Abs(want)
}

func TestFloatMath(t *testing.T) {
	for _, test := range []struct {
		name string
		ref  func(float64) float64
	}{
		{"sqrt", math.Sqrt},
		{"sin", math.Sin},
		{"cos", math.Cos},
		{"tan", math.Tan},
		{"atan", math.Atan},
		{"exp", math.Exp},
		{"log", math.Log},
		{"round", math.Round},
		{"trunc", math.Trunc},
		{"nearbyint", math.RoundToEven},
		{"sinh", math.Sinh},
		{"asin", math.Asin},
		{"cbrt", math.Cbrt},
		{"asinh", math.Asinh},
		{"acosh", math.Acosh},
		{"atanh", math.Atanh},
		{"erf", math.Erf},
		{"erfc", math.Erfc},
		{"tgamma", math.Gamma},
		{"exp2", math.Exp2},
		{"log1p", math.Log1p},
		{"tanh", math.Tanh},
		{"cosh", math.Cosh},
		{"expm1", math.Expm1},
		{"acos", math.Acos},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := mathBuild(t, fmt.Sprintf("volatile float x,y; void main(void){y=%s(x);}", test.name))
			for _, v := range []float32{0, math.Float32frombits(1 << 31), -0.5, 0.125, 0.4, 0.9, 1, -1, 2, 3, math.Pi, 12.5, 1e6, 1e25, math.MaxFloat32, math.SmallestNonzeroFloat32, float32(math.Inf(1)), float32(math.NaN())} {
				m.start()
				m.write("x", uint64(math.Float32bits(v)))
				m.until("@halt")
				got, want := decodeFloat(m.read("y"), 0), float64(float32(test.ref(float64(v))))
				if !mathClose(got, want) {
					t.Errorf("%g got %g want %g", v, got, want)
				}
			}
		})
	}
}

func TestFloatFMA(t *testing.T) {
	m := mathBuild(t, "volatile float a,b,c,r;void main(void){r=fmaf(a,b,c);}")
	rng := rand.New(rand.NewSource(8051))
	for i := range 512 {
		a, b, c := rng.Uint32(), rng.Uint32(), rng.Uint32()
		if i == 0 {
			a, b, c = 0x3f800001, 0x3f7ffffe, 0xbf800000
		}
		m.start()
		m.write("a", uint64(a))
		m.write("b", uint64(b))
		m.write("c", uint64(c))
		m.until("@halt")
		f := func(x uint32) float64 { return float64(math.Float32frombits(x)) }
		v := math.FMA(f(a), f(b), f(c))
		if got, want := m.read("r"), refFloat(v, 0); got != want && !(math.IsNaN(v) && math.IsNaN(decodeFloat(got, 0))) {
			t.Fatalf("fma(%x,%x,%x) got %x want %x", a, b, c, got, want)
		}
	}
}

func TestFloatBinaryMath(t *testing.T) {
	for _, test := range []struct {
		name string
		ref  func(float64, float64) float64
	}{
		{"pow", math.Pow},
		{"fmod", math.Mod},
		{"remainder", math.Remainder},
		{"atan2", math.Atan2},
		{"hypot", math.Hypot},
		{"copysign", math.Copysign},
		{"nextafter", func(x, y float64) float64 { return float64(math.Nextafter32(float32(x), float32(y))) }}} {
		t.Run(test.name, func(t *testing.T) {
			m := mathBuild(t, fmt.Sprintf("volatile float x,y,z; void main(void){z=%s(x,y);}", test.name))
			for _, ab := range [][2]float32{{0, 0}, {1, 2}, {-3, 2}, {4, -2}, {0.5, 0.1}, {1.5, -2.5}, {-2, 3}, {1e20, 3}, {math.SmallestNonzeroFloat32, math.MaxFloat32}, {3, 0}, {float32(math.Inf(1)), 0.5}} {
				a, b := ab[0], ab[1]
				m.start()
				m.write("x", uint64(math.Float32bits(a)))
				m.write("y", uint64(math.Float32bits(b)))
				m.until("@halt")
				got, want := decodeFloat(m.read("z"), 0), float64(float32(test.ref(float64(a), float64(b))))
				if !mathClose(got, want) {
					t.Errorf("%g,%g got %g want %g", a, b, got, want)
				}
			}
		})
	}
}

func TestFloat24Namespace(t *testing.T) {
	m := mathBuild(t, `
 #ifdef FLT24_TRUE_MIN
 #error unexpected 24-bit limit
 #endif
 typedef int float24_t;
 static_assert(sizeof(float24_t)==2);
 volatile __float24 x, y;
 void main(void){ y=nextafter(x,(__float24)1); }`)
	m.start()
	m.write("x", 0)
	m.until("@halt")
	if got := m.read("y"); got != 1 {
		t.Fatalf("nextafter from zero = %#x, want smallest positive subnormal", got)
	}
}

func TestFloatGeneric(t *testing.T) {
	m := mathBuild(t, `
 #include <float24.h>
 #include <fenv.h>
 #pragma STDC FP_CONTRACT OFF
 #pragma STDC FENV_ACCESS ON
 static_assert(FLT_MAX>FLT24_MAX && FLT_TRUE_MIN<FLT24_TRUE_MIN);
 static_assert(sizeof(sin((float24_t)1.0))==3);
 static_assert(sizeof(pow((float24_t)1.0,1.0f))==4);
 static_assert(sizeof((float24_t)1.0+1LL)==3);
 volatile float24_t a;
 volatile float x;
 volatile float24_t y;
 volatile float z;
 volatile int flags;
 void main(void){
 fenv_t env;
 flags=fegetenv(&env)|fesetround(FE_TONEAREST)|fesetenv(FE_DFL_ENV);
 y=sin(a++);
 z=a+x;
 }`)
	m.start()
	m.write("a", 0x3f0000)
	m.write("x", 0x40000000)
	m.until("@halt")
	if m.read("flags") != 0 || m.read("a") != 0x3fc000 || m.read("y") != refFloat(math.Sin(0.5), 8) || m.read("z") != 0x40600000 {
		t.Fatal("mixed types or repeated evaluation")
	}
}

func TestFloatMixedStorage(t *testing.T) {
	m := buildTestImage(t, `
 struct pair {__float24 a; float b;};
 struct pair input={(__float24)1.25,-0.0f};
 const float gain=1.5f;
 volatile float source;
 volatile float output;
 volatile unsigned char flags;
 float apply(__float24 *p,float x){ *p+=x; return *p*gain; }
 void main(void){
 float data[2]={source,input.b};
 __float24 a=input.a;
 output=apply(&a,data[0]);
 flags=(!data[1]) | ((_Bool)data[0]<<1);
 }`)
	m.start()
	m.write("source", 0x40000000)
	m.until("@halt")
	if m.read("flags") != 3 || m.read("output") != refFloat(4.875, 0) {
		t.Fatalf("%x %x", m.read("flags"), m.read("output"))
	}
}

func TestFloatRounding(t *testing.T) {
	m := mathBuild(t, `
 volatile float x,root,wide;
 volatile __float24 narrow;
 void main(void) {
    narrow = x;
    wide = narrow;
    root = sqrtf(x);
 }`)
	rng := rand.New(rand.NewSource(24))
	edges := []uint32{0, 1, 0x7fffff, 0x800000, 0x3f7fffff, 0x3f800001, 0x7f7fffff, 0x7f800000, 0x80000000}
	for i := range 5000 {
		bits := rng.Uint32()
		if i < len(edges) {
			bits = edges[i]
		} else if i < 256 {
			bits = 0x3f800000 | uint32(i)*256 | 128
		}
		v := float64(math.Float32frombits(bits))
		m.start()
		m.write("x", uint64(bits))
		m.until("@halt")
		n := refFloat(v, 8)
		for _, check := range []struct {
			name  string
			want  uint64
			shift int
		}{
			{"narrow", n, 8}, {"wide", n << 8, 0}, {"root", refFloat(math.Sqrt(v), 0), 0},
		} {
			got := m.read(check.name)
			if got != check.want && !(math.IsNaN(decodeFloat(got, check.shift)) && math.IsNaN(decodeFloat(check.want, check.shift))) {
				t.Fatalf("%s(%x) got %x want %x", check.name, bits, got, check.want)
			}
		}
	}
}

// Round independently with math/big and extract the fraction from the
// host's binary64 encoding. Subnormals have fewer than 40 useful bits.
func refDouble(v *big.Float) uint64 {
	var sign uint64
	if v.Signbit() {
		sign = 1 << 47
	}
	if v.IsInf() {
		return sign | 255<<39
	}
	if v.Sign() == 0 {
		return sign
	}
	e := v.MantExp(nil)
	if e < -125 {
		a := new(big.Float).Abs(v)
		a.SetMantExp(a, 165)
		x, _ := a.Float64()
		return sign | uint64(math.RoundToEven(x))
	}
	rounded := new(big.Float).SetPrec(40).Set(v)
	e = rounded.MantExp(nil)
	if e > 128 {
		return sign | 255<<39
	}
	x, _ := rounded.Float64()
	return sign | uint64(e+126)<<39 | (math.Float64bits(x)&(1<<52-1))>>13
}

func TestDoubleConversions(t *testing.T) {
	m := buildTestImage(t, `
 volatile double in;
 volatile float single;
 volatile __float24 small;
 volatile long double fromSmall, fromSingle;
 void main(void){
   small=in;
   single=in;
   fromSmall=small;
   fromSingle=single;
 }`)
	rng := rand.New(rand.NewSource(48))
	for i := range 1500 {
		bits := rng.Uint64() >> 16
		if i < 256 {
			bits = 0x3f8000000000 | uint64(i)<<24 | 0x800000
		}
		if i >= 256 && i < 512 {
			bits = 0x3f8000000000 | uint64(i)<<16 | 0x8000
		}
		m.start()
		m.write("in", bits)
		m.until("@halt")
		v := decodeFloat(bits, doubleShift)
		for _, s := range []struct {
			out, back string
			shift     int
		}{{"single", "fromSingle", 0}, {"small", "fromSmall", 8}} {
			if math.IsNaN(v) {
				if !math.IsNaN(decodeFloat(m.read(s.out), s.shift)) || !math.IsNaN(decodeFloat(m.read(s.back), doubleShift)) {
					t.Fatal("lost NaN")
				}
				continue
			}
			want := refFloat(v, s.shift)
			if got := m.read(s.out); got != want {
				t.Fatalf("%s(%x) got %x want %x", s.out, bits, got, want)
			}
			if got := m.read(s.back); got != want<<(16+s.shift) {
				t.Fatalf("%s(%x) got %x", s.back, bits, got)
			}
		}
	}
}

func TestDoubleVariadic(t *testing.T) {
	m := mathBuild(t, `
 #include <stdarg.h>
 volatile float x;
 volatile __float24 y;
 volatile long double z;
 volatile double out;
 double sum(int n,...){
    va_list ap;
    va_start(ap,n);
    double a=va_arg(ap,double);
    double b=va_arg(ap,double);
    long double c=va_arg(ap,long double);
    va_end(ap);
    return a+b+c;
 }
 void main(void){out=sum(3,x,y,z);}`)
	m.start()
	m.write("x", 0x3fc00000)
	m.write("y", 0xbf0000)
	m.write("z", 0x3f8000000002)
	m.until("@halt")
	if got := m.read("out"); got != 0x400000000001 {
		t.Fatalf("sum got %x", got)
	}
}

func TestDoubleClass(t *testing.T) {
	m := mathBuild(t, `
 static_assert(DBL_MANT_DIG==40 && DBL_MAX>FLT_MAX && DBL_TRUE_MIN<FLT_TRUE_MIN);
 static_assert(1+DBL_EPSILON>1 && 1+DBL_EPSILON/2==1);
 static_assert(_Generic(LDBL_MAX,long double:1,default:0));
 volatile double x;
 volatile unsigned char flags;
 void main(void){ flags=fpclassify(x)|(signbit(x)<<4); }`)
	for bits, want := range map[uint64]uint64{0: 0, 1: 1, 1 << 39: 2, 0x7f7fffffffff: 2, 0x7f8000000000: 3, 0x7f8000000001: 4} {
		for _, sign := range []uint64{0, 1} {
			m.start()
			m.write("x", bits|sign<<47)
			m.until("@halt")
			if got := m.read("flags"); got != want|sign<<4 {
				t.Fatalf("%x sign %d got %x", bits, sign, got)
			}
		}
	}
}

func TestFloatLiteralNarrowing(t *testing.T) {
	for _, tc := range []struct{ typ, expr string }{
		{"float", "%s1.5 * x"},
		{"float", "x / %s10.0"},
		{"float", "x / %s0.5"},
		{"__float24", "x - %s1.0"},
		{"__float24", "x * %s0.25"},
	} {
		t.Run(tc.typ+tc.expr, func(t *testing.T) {
			build := func(cast string) *imageMachine {
				return buildTestImage(t, "volatile "+tc.typ+" x,y; void main(void){y="+fmt.Sprintf(tc.expr, cast)+";}")
			}
			got, want := build(""), build("("+tc.typ+")")
			if len(got.out.Image) > len(want.out.Image) {
				t.Fatal("unsuffixed literal cost extra flash")
			}
			shift := 0
			if tc.typ == "__float24" {
				shift = 8
			}
			for _, bits := range []uint64{0, 0x80000000, 0x100, 0x7fff00, 0x800000, 0x3f800000, 0x7f7fff00, 0x7f800000, 0xff800000, 0x7fc00000} {
				run := func(m *imageMachine) uint64 {
					m.start()
					m.write("x", bits>>shift)
					m.until("@halt")
					return m.read("y")
				}
				if a, b := run(got), run(want); a != b {
					t.Fatalf("input %x: got %x, want %x", bits, a, b)
				}
			}
		})
	}
}

func TestFloatLiteralComparison(t *testing.T) {
	m := buildTestImage(t, `volatile float x; volatile unsigned char flags, reads;
	float get(void){ reads++; return x; }
	void main(void){
	    flags = (x < 0.1) | ((0.1 <= x)<<1) | ((x > -0.1)<<2) | ((-0.1 >= x)<<3)
	          | ((get() == 0.1)<<4) | ((0.1 != get())<<5) | ((x <= 1.0)<<6);
	}`)
	for name := range m.out.Map.Code {
		if strings.Contains(name, "__fp48") {
			t.Fatal(name)
		}
	}
	for _, bits := range []uint32{0, 0x80000000, 0x3dcccccc, 0x3dcccccd, 0xbdcccccc, 0xbdcccccd, 0x3f800000, 0x7f800000, 0xff800000, 0x7fc00000} {
		m.start()
		m.write("x", uint64(bits))
		m.until("@halt")
		x := float64(math.Float32frombits(bits))
		var want uint64
		for bit, ok := range []bool{x < 0.1, 0.1 <= x, x > -0.1, -0.1 >= x, x == 0.1, x != 0.1, x <= 1} {
			if ok {
				want |= 1 << bit
			}
		}
		if got := m.read("flags"); got != want || m.read("reads") != 2 {
			t.Fatalf("input %x: got %x, want %x, reads %d", bits, got, want, m.read("reads"))
		}
	}
}

func TestFloatLiteralDoubleRounding(t *testing.T) {
	// The 40-bit significand rounds away the low bit of x in 1+x.
	// The resulting binary32 midpoint rounds to even. Direct addition
	// in binary32 would round above the midpoint.
	m := buildTestImage(t, `volatile float x,y,z;void main(void){y=x+1.0; z=x+1.0f;}`)
	m.start()
	m.write("x", 0x33800001)
	m.until("@halt")
	if m.read("y") != 0x3f800000 || m.read("z") != 0x3f800001 {
		t.Fatalf("wide %x narrow %x", m.read("y"), m.read("z"))
	}
}

func TestFloatArithmeticSize(t *testing.T) {
	dev, err := target.Parse("efm8bb31f64g")
	if err != nil {
		t.Fatal(err)
	}
	limit := 0
	out, err := CompileFilesWithOptions([]string{"../../benchmarks/float/arithmetic.c"}, nil, nil, Options{Target: dev, SpeedLimit: &limit})
	if err != nil {
		t.Fatal(err)
	}
	if size := len(out.Image); size > 1250 {
		t.Fatalf("binary32 arithmetic image uses %d bytes", size)
	}
}

// Keep division as the only operation so the packer's left-normalization
// path is unreachable. Exercise both sides of the quotient's leading bit.
func TestStandaloneFloatDivision(t *testing.T) {
	for _, f := range floatFormats {
		t.Run(f.typ, func(t *testing.T) {
			m := buildTestImage(t, fmt.Sprintf("volatile %s x,y,z; void main(void){z=x/y;}", f.typ))
			if size := len(m.out.Image); f.typ == "float" && size > 540 {
				t.Fatalf("binary32 division image uses %d bytes", size)
			}
			unit := uint64(1) << (23 - f.shift)
			one, two, inf, sign := 127*unit, 128*unit, 255*unit, 256*unit
			for _, tc := range []struct{ x, y, want uint64 }{
				{one, one, one}, {one, two, one - unit}, {two, one, two},
				{1, two, 0}, {3, two, 2}, {5, two, 2}, {sign | 1, two, sign},
				{1, two - 1, 1}, {1, two + 1, 0}, {1, 1, one},
				{unit, one, unit}, {unit - 1, one, unit - 1},
				{inf - 1, one, inf - 1}, {254 * unit, 126 * unit, inf},
				{254 * unit, 126*unit + 1, inf - 2},
				{one, sign, sign | inf}, {sign | inf, one, sign | inf}, {one, inf, 0},
			} {
				m.start()
				m.write("x", tc.x)
				m.write("y", tc.y)
				m.until("@halt")
				if got := m.read("z"); got != tc.want {
					t.Fatalf("%x / %x got %x want %x", tc.x, tc.y, got, tc.want)
				}
			}
		})
	}
}

func TestNormalFloatFactors(t *testing.T) {
	m := buildTestImage(t, `volatile float x,y,z;
void main(void) {y=-1.5f*x; z=x/2.5f;}`)
	for _, bits := range []uint32{0, 1, 2, 3, 0x007fffff, 0x00800000, 0x3fc00000, 0x7f7fffff, 0x7f800000, 0x7fc00000, 0x80000000, 0xff800000} {
		m.start()
		m.write("x", uint64(bits))
		m.until("@halt")
		x := math.Float32frombits(bits)
		for name, want := range map[string]float32{"y": -1.5 * x, "z": x / 2.5} {
			got := uint32(m.read(name))
			if got != math.Float32bits(want) && !(math.IsNaN(float64(want)) && math.IsNaN(float64(math.Float32frombits(got)))) {
				t.Fatalf("%s(%x) got %x want %x", name, bits, got, math.Float32bits(want))
			}
		}
	}
}
