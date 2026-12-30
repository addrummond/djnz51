package mcs51

import (
	"fmt"
	"math/big"
	"math/bits"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
)

// Enter through startup, inject volatile input once at main, and inspect
// actual linked RAM after the return. No test-specific C runtime needed.
func c23Probe(t *testing.T, src string) (*emu.CPU, Map, func()) {
	t.Helper()
	out, err := compileSerialSource(t, src)
	if err != nil {
		t.Fatal(err)
	}
	c := &emu.CPU{Target: out.Map.Device()}
	for a, v := range out.Image {
		c.Code[a] = v
	}
	c.Reset()
	runTo := func(name string) {
		pc, ok := out.Map.Code[name]
		if !ok {
			t.Fatalf("missing %s", name)
		}
		for range 1000000 {
			if int(c.PC) == pc {
				return
			}
			if err := c.Step(); err != nil {
				t.Fatal(err)
			}
		}
		t.Fatalf("did not reach %s", name)
	}
	runTo("main")
	entry := *c
	return c, out.Map, func() { runTo("@halt"); c.PC = entry.PC; c.SetDirect(0x81, entry.Direct(0x81)) }
}

func TestC23Bits(t *testing.T) {
	c, m, run := c23Probe(t, `
#include <stdbit.h>
#include <stdint.h>
#if __STDC_ENDIAN_NATIVE__ != __STDC_ENDIAN_LITTLE__ || __STDC_VERSION_STDBIT_H__ != 202311L
#error wrong target
#endif
volatile uint8_t x;
[[djnz51::data]] volatile uint8_t results[14];
static_assert(sizeof(stdc_bit_floor((unsigned char)1))==1);
static_assert(sizeof(stdc_bit_width((unsigned char)1))==2);
void main(void){
 unsigned char v=x;
 results[0]=stdc_leading_zeros(v);
 results[1]=stdc_leading_ones(v);
 results[2]=stdc_trailing_zeros(v);
 results[3]=stdc_trailing_ones(v);
 results[4]=stdc_first_leading_one(v);
 results[5]=stdc_first_leading_zero(v);
 results[6]=stdc_first_trailing_one(v);
 results[7]=stdc_first_trailing_zero(v);
 results[8]=stdc_count_ones(v);
 results[9]=stdc_count_zeros(v);
 results[10]=stdc_has_single_bit(v);
 results[11]=stdc_bit_width(v);
 results[12]=stdc_bit_floor(v);
 results[13]=v<=128 ? stdc_bit_ceil(v) : 0;
}`)
	for i := range 256 {
		x := byte(i)
		c.IRAM[m.Data["x"]] = x
		run()
		l, r := bits.LeadingZeros8, bits.TrailingZeros8
		first := func(n int) int { return (n + 1) % 9 }
		var one, floor, ceil int
		if bits.OnesCount8(x) == 1 {
			one = 1
		}
		if x != 0 {
			floor = 1 << (bits.Len8(x) - 1)
		}
		if i <= 128 {
			ceil = 1 << bits.Len8(byte(max(i-1, 0)))
		}
		for j, v := range []int{l(x), l(^x), r(x), r(^x), first(l(x)), first(l(^x)), first(r(x)), first(r(^x)), bits.OnesCount8(x), 8 - bits.OnesCount8(x), one, bits.Len8(x), floor, ceil} {
			if got := c.IRAM[m.Data["results"]+j]; int(got) != v {
				t.Fatalf("x=%d result[%d]=%d want %d", i, j, got, v)
			}
		}
	}
}

func TestC23CheckedBytes(t *testing.T) {
	c, m, run := c23Probe(t, `
#include <stdckdint.h>
volatile unsigned char x,y;
[[djnz51::data]] volatile unsigned char results[6];
void main(void){
 unsigned char a=x,b=y;
 results[1]=ckd_add(&results[0],a,b);
 results[3]=ckd_sub(&results[2],a,b);
 results[5]=ckd_mul(&results[4],a,b);
}`)
	for x := range 256 {
		for y := range 256 {
			c.IRAM[m.Data["x"]] = byte(x)
			c.IRAM[m.Data["y"]] = byte(y)
			run()
			for j, v := range []int{x + y, x - y, x * y} {
				k := m.Data["results"] + 2*j
				if c.IRAM[k] != byte(v) || c.IRAM[k+1] > 1 || (c.IRAM[k+1] != 0) != (v < 0 || v > 255) {
					t.Fatalf("%d op%d %d = %d flag %d, want %d", x, j, y, c.IRAM[k], c.IRAM[k+1], v)
				}
			}
		}
	}
}

func TestC23MixedArithmetic(t *testing.T) {
	type integer struct {
		name   string
		width  int
		signed bool
	}
	u8 := integer{"unsigned char", 1, false}
	i8 := integer{"signed char", 1, true}
	i16 := integer{"int", 2, true}
	u16 := integer{"unsigned", 2, false}
	u24 := integer{"unsigned __int24", 3, false}
	i32 := integer{"long", 4, true}
	u32 := integer{"unsigned long", 4, false}
	i64 := integer{"long long", 8, true}
	u64 := integer{"unsigned long long", 8, false}
	for _, tc := range []struct{ a, b, r integer }{
		{i8, i8, i8}, {u8, i8, u8}, {i16, u16, i8}, {u16, u16, u16}, {i16, u8, u24}, {u24, u24, u24}, {u32, i32, i64}, {u32, u32, i32}, {u64, i64, i64}, {i64, i64, u64}, {u64, u64, u64}, {i64, u8, u8},
	} {
		for _, op := range []string{"add", "sub", "mul"} {
			t.Run(fmt.Sprintf("%s/%s_%s_to_%s", op, tc.a.name, tc.b.name, tc.r.name), func(t *testing.T) {
				c, m, run := c23Probe(t, fmt.Sprintf(`
#include <stdckdint.h>
[[djnz51::data]] volatile %s x;
[[djnz51::data]] volatile %s y;
[[djnz51::data]] volatile %s r;
volatile unsigned char flag;
void main(void){ flag=ckd_%s(&r,x,y); }
`, tc.a.name, tc.b.name, tc.r.name, op))
				values := func(v integer) []uint64 {
					sign := uint64(1) << (v.width*8 - 1)
					return []uint64{0, 1, 2, 127, 128, sign - 1, sign, sign + 1, 2*sign - 1, 0x59bd5c79871b2ac5}
				}
				inject := func(name string, v integer, n uint64) *big.Int {
					mask := uint64(1)<<(v.width*8) - 1
					n &= mask
					for i := range v.width {
						c.IRAM[m.Data[name]+i] = byte(n >> (8 * i))
					}
					if v.signed && n > mask/2 {
						return big.NewInt(int64(n | ^mask))
					}
					return new(big.Int).SetUint64(n)
				}
				modulus := new(big.Int).Lsh(big.NewInt(1), uint(tc.r.width*8))
				for _, a := range values(tc.a) {
					for _, b := range values(tc.b) {
						x, y := inject("x", tc.a, a), inject("y", tc.b, b)
						run()
						z := new(big.Int)
						switch op {
						case "add":
							z.Add(x, y)
						case "sub":
							z.Sub(x, y)
						case "mul":
							z.Mul(x, y)
						}
						residue := new(big.Int).Mod(z, modulus)
						var got uint64
						for i := range tc.r.width {
							got |= uint64(c.IRAM[m.Data["r"]+i]) << (8 * i)
						}
						want := residue.Uint64()
						if tc.r.signed && residue.Bit(tc.r.width*8-1) != 0 {
							residue.Sub(residue, modulus)
						}
						flag := c.IRAM[m.Data["flag"]]
						if got != want || flag > 1 || (flag != 0) != (z.Cmp(residue) != 0) {
							t.Fatalf("%s %s %s = %#x flag %d, mathematical %s, converted %s", x, op, y, got, flag, z, residue)
						}
					}
				}
			})
		}
	}
}

func TestC23WideBits(t *testing.T) {
	for _, v := range []struct {
		typ   string
		width int
	}{
		{"unsigned short", 16}, {"unsigned int", 16}, {"uint24_t", 24}, {"unsigned long", 32}, {"unsigned long long", 64},
	} {
		t.Run(v.typ, func(t *testing.T) {
			c, m, run := c23Probe(t, fmt.Sprintf(`
#include <stdint.h>
#include <stdbit.h>
typedef %s T;
[[djnz51::data]] volatile T x,low,high;
[[djnz51::data]] volatile unsigned char results[4];
static_assert(_Generic(stdc_bit_floor((T)0), T:1,default:0));
void main(void) {
 T n=x;
 low=stdc_bit_floor(n);
 high=stdc_bit_ceil(n);
 results[0]=stdc_count_ones(n);
 results[1]=stdc_trailing_zeros(n);
 results[2]=stdc_leading_zeros(n);
 results[3]=stdc_has_single_bit(n);
}`, v.typ))
			for _, n := range []uint64{0, 1, 7, 256, 0x71a1, 1<<(v.width-1) - 1, 1 << (v.width - 1)} {
				for i := range v.width / 8 {
					c.IRAM[m.Data["x"]+i] = byte(n >> (8 * i))
				}
				run()
				var floor, ceil uint64
				if n != 0 {
					floor = 1 << (bits.Len64(n) - 1)
				}
				ceil = 1 << bits.Len64(max(1, n)-1)
				for i := range v.width / 8 {
					if c.IRAM[m.Data["low"]+i] != byte(floor>>(8*i)) || c.IRAM[m.Data["high"]+i] != byte(ceil>>(8*i)) {
						t.Fatalf("bad floor or ceil at %#x, byte %d", n, i)
					}
				}
				single := 0
				if n == floor && n != 0 {
					single = 1
				}
				for j, want := range []int{bits.OnesCount64(n), min(v.width, bits.TrailingZeros64(n)), v.width - bits.Len64(n), single} {
					if got := c.IRAM[m.Data["results"]+j]; int(got) != want {
						t.Fatalf("%#x [%d]=%d want %d", n, j, got, want)
					}
				}
			}
		})
	}
}

func TestC23Expressions(t *testing.T) {
	c, m, run := c23Probe(t, `
#include <stdint.h>
#include <stdbit.h>
#include <stdckdint.h>
#if __STDC_VERSION__ != 201112L || __STDC_VERSION_STDCKDINT_H__ != 202311L
#error wrong version
#endif
constexpr uint8_t slots=9;
volatile uint8_t input;
[[djnz51::data]] volatile uint8_t out[slots];
bool plus(volatile uint8_t *p,uint8_t v){return ckd_add(p,v,1);}
void main(void){
 constexpr unsigned unused_slot=slots*2;
 constexpr uint8_t z=10;
 const uint8_t *p=&z;
 out[0]=*p;
 uint8_t i=1;
 out[2]=ckd_add(&out[i++],input++,255);
 out[3]=stdc_count_ones(input++);
 out[4]=i;
 out[5]=plus(out+6,255);
 out[7]=unused_slot;
 out[8]=input;
}`)
	c.IRAM[m.Data["input"]] = 2
	run()
	for i, v := range []byte{10, 1, 1, 2, 2, 1, 0, 18, 4} {
		if got := c.IRAM[m.Data["out"]+i]; got != v {
			t.Errorf("out[%d]=%d, want %d", i, got, v)
		}
	}
	for name := range m.StorageBytes {
		if strings.HasSuffix(name, ".unused_slot") {
			t.Fatal("unaddressed constant reserved RAM")
		}
	}
}

func TestC23HeaderDiagnostics(t *testing.T) {
	for _, bad := range []string{
		"ckd_add(&r,1.0,2)", "ckd_mul(&r,1,(char)1)", "ckd_sub(&r,n,1)", "ckd_add(&v,1,2)", "ckd_add(&b,1,1)",
		"ckd_add(&r,b,1)", "ckd_sub(&r,&r,1)", "ckd_mul(0,1,2)", "stdc_count_ones(-1)", "stdc_bit_floor(b)",
	} {
		if _, err := compileSerialSource(t, `#include <stdckdint.h>
#include <stdbit.h>
int r; bool b; const int v=2; enum E{A,B} n;
void main(void){`+bad+`;}`); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

// Exercise the two-output selector on direct DATA, including OV when
// unsigned carry and signed overflow give opposite answers.
func TestCheckedByteFlags(t *testing.T) {
	for _, signed := range []bool{false, true} {
		typ := "unsigned char"
		if signed {
			typ = "signed char"
		}
		src := fmt.Sprintf(`
#include <stdckdint.h>
[[djnz51::data]] volatile %s x,y,sum,difference;
[[djnz51::data]] volatile unsigned char carry,borrow;
void main(void){
 carry=ckd_add(&sum,x,y);
 borrow=ckd_sub(&difference,x,y);
}`, typ)
		c, m, run := c23Probe(t, src)
		if m.FunctionBytes["main"] > 28 {
			t.Fatalf("byte checks use %d bytes", m.FunctionBytes["main"])
		}
		for x := range 256 {
			for y := range 256 {
				c.IRAM[m.Data["x"]] = byte(x)
				c.IRAM[m.Data["y"]] = byte(y)
				run()
				a, b, lo, hi := x, y, 0, 255
				if signed {
					a, b, lo, hi = int(int8(x)), int(int8(y)), -128, 127
				}
				check := func(name, flag string, v int) {
					want := byte(0)
					if v < lo || v > hi {
						want = 1
					}
					if c.IRAM[m.Data[name]] != byte(v) || c.IRAM[m.Data[flag]] != want {
						t.Fatalf("%s %s(%d,%d): got %d, %d; want %d, %d", typ, name, a, b, c.IRAM[m.Data[name]], c.IRAM[m.Data[flag]], byte(v), want)
					}
				}
				check("sum", "carry", a+b)
				check("difference", "borrow", a-b)
			}
		}
	}
}
