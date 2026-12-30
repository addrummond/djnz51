package mcs51

import (
	"fmt"
	"math/bits"
	"strings"
	"testing"
)

// Use the target's narrowing and signed wrap rules. Promote both bytes to
// int before choosing a common rank, even when one of them is unsigned.
type probeInteger struct {
	name   string
	width  int
	signed bool
}

func (t probeInteger) convert(v uint64) uint64 {
	n := 64 - t.width
	if t.signed {
		return uint64(int64(v<<n) >> n)
	}
	return v << n >> n
}

var historicalTypes = []probeInteger{
	{"signed char", 8, true}, {"unsigned char", 8, false},
	{"int", 16, true}, {"unsigned", 16, false},
	{"__int24", 24, true}, {"unsigned __int24", 24, false},
	{"long", 32, true}, {"unsigned long", 32, false},
	{"long long", 64, true}, {"unsigned long long", 64, false},
}

var historicalValues = []uint64{
	0, 1, 2, 7, 127, 128, 255, 256, 32767, 32768, 65535, 65536,
	0x7fffff, 0x800000, 0xffffff, 0x7fffffff, 0x80000000, 0xffffffff,
	0x7fffffffffffffff, 0x8000000000000000, ^uint64(0), 0x97a61c8122ead50b,
}

func TestHistoricalIntegerConversions(t *testing.T) {
	types, vals := historicalTypes, historicalValues
	for i, a := range types {
		for j, b := range types {
			t.Run(a.name+"/"+b.name, func(t *testing.T) {
				c := types[max(2, i, j)]
				src := fmt.Sprintf(`volatile %s left; volatile %s right;
 volatile unsigned long long delta, chosen, mixed, mul, quot, rem;
 volatile unsigned char flags;
 void main(void){
 %s a=left; %s b=right;
 delta=a-b;
 mul=a*b;
 if(b) {quot=a/b; rem=a%%b;}
 chosen=a<b?a:b;
 mixed=(a^b)+(a&b);
 flags=(a<b)+2*(a==b)+4*(a>b)+8*(a-b<0);
 }`, a.name, b.name, a.name, b.name)
				m := buildTestImage(t, src)
				for _, x := range vals {
					for _, y := range vals {
						u, v := c.convert(a.convert(x)), c.convert(b.convert(y))
						if c.signed && int64(u) == -1<<(c.width-1) && int64(v) == -1 {
							continue
						}
						m.start()
						m.write("left", x)
						m.write("right", y)
						m.until("@halt")
						d := c.convert(u - v)
						less := u < v
						if c.signed {
							less = int64(u) < int64(v)
						}
						flag, chosen := uint64(4), v
						if less {
							flag, chosen = 1, u
						} else if u == v {
							flag = 2
						}
						if c.signed && int64(d) < 0 {
							flag |= 8
						}
						want := []uint64{d, chosen, c.convert(u | v), flag, c.convert(u * v)}
						if v != 0 {
							q, r := u/v, u%v
							if c.signed {
								q, r = uint64(int64(u)/int64(v)), uint64(int64(u)%int64(v))
							}
							want = append(want, q, r)
						}
						for k, w := range want {
							name := []string{"delta", "chosen", "mixed", "flags", "mul", "quot", "rem"}[k]
							if got := m.read(name); got != w {
								t.Fatalf("%s x=%#x y=%#x got %#x want %#x\n%s", name, u, v, got, w, src)
							}
						}
					}
				}
			})
		}
	}
}

func TestHistoricalShiftConditions(t *testing.T) {
	for _, typ := range historicalTypes {
		t.Run(typ.name, func(t *testing.T) {
			src := fmt.Sprintf(`volatile %s left;
 volatile unsigned char n;
 volatile unsigned long long shifted, joined;
 volatile unsigned char condition;
 void main(void){
 %s x=left;
 unsigned char k=n;
 shifted=x>>k;
 unsigned long long a=(unsigned long long)x;
 joined=(a>>k) | (a<<((64-k)&63));
 condition=((x>>k)>0) ? (unsigned char)(x>>k) : 37;
 }`, typ.name, typ.name)
			m := buildTestImage(t, src)
			for _, raw := range historicalValues {
				for k := range max(16, typ.width) {
					m.start()
					m.write("left", raw)
					m.write("n", uint64(k))
					m.until("@halt")
					x := typ.convert(raw)
					v := x >> k
					if typ.signed {
						v = uint64(int64(x) >> k)
					}
					cond := uint64(37)
					if v != 0 && (!typ.signed || int64(v) > 0) {
						cond = v & 255
					}
					if m.read("shifted") != v || m.read("joined") != bits.RotateLeft64(x, -k) || m.read("condition") != cond {
						t.Fatalf("x=%#x k=%d got %#x %#x %#x want %#x %#x %#x", x, k, m.read("shifted"), m.read("joined"), m.read("condition"), v, bits.RotateLeft64(x, -k), cond)
					}
				}
			}
		})
	}
}

// Exercise both short comparison chains and dense jump tables across
// sign changes and byte boundaries. The controlling expression runs once.
func TestHistoricalSwitchBoundaries(t *testing.T) {
	for _, typ := range historicalTypes {
		for _, n := range []int{3, 10} {
			t.Run(fmt.Sprintf("%s/%d", typ.name, n), func(t *testing.T) {
				var cases strings.Builder
				expected := map[uint64]uint64{}
				var inputs []uint64
				base := uint64(1)<<(typ.width-1) - 2
				if typ.signed {
					base = ^uint64(1)
				}
				if typ.width > 8 && !typ.signed {
					base = 254
				}
				for j := -2; j < n+2; j++ {
					v := typ.convert(base + uint64(j))
					inputs = append(inputs, v, typ.convert(v^256), typ.convert(v^0x10000))
					if j >= 0 && j < n {
						fmt.Fprintf(&cases, "case %d: code=%d;break;\n", int64(v), j+1)
						expected[v] = uint64(j + 1)
					}
				}
				src := fmt.Sprintf(`volatile %s input; volatile unsigned char code;
 void main(void){switch(input++){%s default:code=0;}}`, typ.name, cases.String())
				m := buildTestImage(t, src)
				for _, v := range inputs {
					m.start()
					m.write("input", v)
					m.until("@halt")
					if got := m.read("code"); got != expected[v] || typ.convert(m.read("input")) != typ.convert(v+1) {
						t.Fatalf("input=%#x got %d next=%#x want %d\n%s", v, got, m.read("input"), expected[v], src)
					}
				}
			})
		}
	}
}

func TestHistoricalFloatingConditions(t *testing.T) {
	for _, f := range floatFormats {
		t.Run(f.typ, func(t *testing.T) {
			m := buildTestImage(t, fmt.Sprintf(`typedef %s T;
 volatile T input,neg,added,copy;
 volatile unsigned char flags;
 void main(void){
 T a=input;
 _Bool b=a;
 neg=-a;
 added=a+(T)0;
 copy=(a<0)?-a:a;
 flags=b|((!!a)<<1)|((a?1:0)<<2)|((a==a)<<3)|((a!=0)<<4)|((a&&1)<<5)|((a||0)<<6);
 }`, f.typ))
			sign := uint64(1) << (31 - f.shift)
			inf := uint64(255) << (23 - f.shift)
			for _, value := range []uint64{0, 1, 2, sign, sign | 1, inf - 1, inf, inf | sign, inf | (sign >> 9), refFloat(1, f.shift), refFloat(-1, f.shift)} {
				m.start()
				m.write("input", value)
				m.until("@halt")
				flags := uint64(127)
				if value&^sign == 0 {
					flags = 8
				}
				if value&^sign > inf {
					flags &^= 8
				}
				if got := m.read("flags"); got != flags {
					t.Fatalf("x=%#x got flags=%#x want %#x", value, got, flags)
				}
				if value&^sign > inf {
					continue
				}
				sum, magnitude := value, value
				if value == sign {
					sum = 0
				} else {
					magnitude &^= sign
				}
				if m.read("neg") != value^sign || m.read("copy") != magnitude || m.read("added") != sum {
					t.Fatalf("x=%#x neg=%#x copy=%#x added=%#x", value, m.read("neg"), m.read("copy"), m.read("added"))
				}
			}
		})
	}
}
