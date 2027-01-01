package mcs51

import (
	"fmt"
	"strings"
	"testing"
)

func TestCarrySelection(t *testing.T) {
	const src = "volatile %s a,b,z,r; void main(void){ %s x=a,y=b,q=z; %s z=q; r=x; }"
	for _, typ := range []string{"unsigned", "unsigned __int24", "unsigned long", "unsigned long long"} {
		for _, tc := range []struct {
			stmt     string
			bit      func(x, y uint64) bool
			subtract bool
		}{
			{"q=(q<<1)|(x>=y);", func(x, y uint64) bool { return x >= y }, false},
			{"q=(q<<1)|(x<y);", func(x, y uint64) bool { return x < y }, false},
			{"q=(q<<1)|(x>y);", func(x, y uint64) bool { return x > y }, false},
			{"q=(q<<1)|(x<=y);", func(x, y uint64) bool { return x <= y }, false},
			{"q<<=1; if(x>=y){x-=y; q|=1;}", func(x, y uint64) bool { return x >= y }, true},
		} {
			t.Run(typ+tc.stmt, func(t *testing.T) {
				m := buildTestImage(t, fmt.Sprintf(src, typ, typ, tc.stmt))
				n := len(m.slot("z"))
				mask := uint64(1)<<(8*n) - 1
				if n <= 4 && strings.Count(m.out.Listing, "SUBB") != n {
					t.Fatalf("expected one subtraction\n%s", m.out.Listing)
				}
				for _, x := range []uint64{0, 1, 255, 256, mask / 2, mask/2 + 1, mask} {
					for _, y := range []uint64{0, 1, 255, 256, mask / 2, mask/2 + 1, mask} {
						m.start()
						m.write("a", x)
						m.write("b", y)
						m.write("z", mask-1)
						m.until("@halt")
						q, r := (mask-1)<<1&mask, x
						if tc.bit(x, y) {
							q |= 1
							if tc.subtract {
								r -= y
							}
						}
						if m.read("z") != q || m.read("r") != r {
							t.Fatalf("%x,%x: got %x,%x want %x,%x", x, y, m.read("z"), m.read("r"), q, r)
						}
					}
				}
			})
		}
	}
}

func TestShiftAndAdd(t *testing.T) {
	for _, rhs := range []string{"x", "y"} {
		m := buildTestImage(t, "volatile unsigned long a,b,z,r; void main(void){unsigned long x=a,y=b,q=z;if(y&1)q+="+rhs+"; y>>=1;z=q;r=y;}")
		for _, y := range []uint64{0, 1, 2, 3, 0x7fffffff, 0x80000000, 0xffffffff} {
			m.start()
			m.write("a", 0x10001)
			m.write("b", y)
			m.write("z", 0xfffffffe)
			m.until("@halt")
			want := uint64(0xfffffffe)
			if y&1 != 0 {
				if rhs == "y" {
					want += y
				} else {
					want += 0x10001
				}
			}
			if m.read("z") != want&0xffffffff || m.read("r") != y>>1 {
				t.Fatalf("add %s with y=%x: got %x,%x", rhs, y, m.read("z"), m.read("r"))
			}
		}
	}
}

func TestPowerOfTwoQuotients(t *testing.T) {
	for _, tc := range []struct {
		typ, suffix string
		width       int
	}{
		{"unsigned", "u", 16},
		{"unsigned __int24", "ul", 24},
		{"unsigned long", "ul", 32},
		{"unsigned long long", "ull", 64},
	} {
		mask := uint64(1)<<tc.width - 1
		for shift := 1; shift < tc.width; shift++ {
			divisor := uint64(1) << shift
			m := buildTestImage(t, fmt.Sprintf(`
 volatile %[1]s input, output;
 volatile unsigned char narrow;
 void main(void) {
     output = input / (%[1]s)%[2]d%[3]s;
     narrow = input / (%[1]s)%[2]d%[3]s;
 }`, tc.typ, divisor, tc.suffix))
			for _, x := range []uint64{0, 1, divisor - 1, divisor, divisor + 1, mask, mask & 0xa50fc34b5827fe19} {
				m.start()
				m.write("input", x)
				m.until("@halt")
				if want := x / divisor; m.read("output") != want || m.read("narrow") != want&255 {
					t.Fatalf("%s %x / %x: got %x and %x, want %x and %x", tc.typ, x, divisor, m.read("output"), m.read("narrow"), want, want&255)
				}
			}
		}
	}
}

func TestPNGRowBytes(t *testing.T) {
	m := buildTestImage(t, benchmarkSource(t, "png_row.c"))
	if size := len(m.out.Image); size > 52 {
		t.Errorf("PNG row size uses %d bytes", size)
	}
	for width := range uint64(65536) {
		m.start()
		m.write("width", width)
		m.write("row_bytes", 0xffff)
		m.until("@halt")
		want := uint64(0xffff)
		if width <= 65528 {
			want = width / 8
			if width%8 != 0 {
				want++
			}
		}
		if got := m.read("row_bytes"); got != want {
			t.Fatalf("width %d: got %d, want %d", width, got, want)
		}
	}
}

func TestSignedPowerOfTwoQuotients(t *testing.T) {
	checkSignedPower(t, "/", func(x, y int64) int64 { return x / y })
}

func TestSignedPowerOfTwoRemainders(t *testing.T) {
	checkSignedPower(t, "%", func(x, y int64) int64 { return x % y })
}

func checkSignedPower(t *testing.T, op string, expected func(int64, int64) int64) {
	t.Helper()
	for _, tc := range []struct {
		typ   string
		width int
	}{
		{"int", 16}, {"__int24", 24}, {"long", 32}, {"long long", 64},
	} {
		mask := uint64(1)<<tc.width - 1
		minimum := int64(-1) << (tc.width - 1)
		for shift := 1; shift < tc.width-1; shift++ {
			divisor := int64(1) << shift
			m := buildTestImage(t, fmt.Sprintf(`
 volatile %[1]s input, output;
 volatile unsigned char narrow;
 void main(void) {
     output = input %[3]s (%[1]s)%[2]dll;
     narrow = input %[3]s (%[1]s)%[2]dll;
 }`, tc.typ, divisor, op))
			for _, x := range []int64{minimum, minimum + 1, -divisor - 1, -divisor, -divisor + 1, -256, -1, 0, 1, 256, divisor - 1, divisor, divisor + 1, ^minimum} {
				m.start()
				m.write("input", uint64(x))
				m.until("@halt")
				want := uint64(expected(x, divisor)) & mask
				if m.read("output") != want || m.read("narrow") != want&255 {
					t.Fatalf("%s %d %s %d: got %x and %x, want %x and %x", tc.typ, x, op, divisor, m.read("output"), m.read("narrow"), want, want&255)
				}
			}
		}
	}
}

func TestCubicMidpoint(t *testing.T) {
	m := buildTestImage(t, benchmarkSource(t, "cubic_midpoint.c"))
	if size := len(m.out.Image); size > 127 {
		t.Errorf("cubic midpoint uses %d bytes", size)
	}
	points := []int{-128, -127, -64, -1, 0, 1, 63, 126, 127}
	for _, a := range points {
		for _, b := range points {
			for _, c := range points {
				for _, d := range points {
					m.start()
					m.write("a", uint64(a))
					m.write("b", uint64(b))
					m.write("c", uint64(c))
					m.write("d", uint64(d))
					m.until("@halt")
					controls := []int{a, b, c, d}
					for n := len(controls); n > 1; n-- {
						for i := 0; i < n-1; i++ {
							controls[i] = (controls[i] + controls[i+1]) / 2
						}
					}
					if got := int(int8(m.read("midpoint"))); got != controls[0] {
						t.Fatalf("points %v: got %d, want %d", []int{a, b, c, d}, got, controls[0])
					}
				}
			}
		}
	}
}

func TestByteComparisonShift(t *testing.T) {
	const src = `volatile unsigned char a,b,c; volatile unsigned z;
	void main(void) {
		unsigned char x=a,y=b,t=c;
		unsigned q=z;
		%s
		z=q;
	}`
	for _, tc := range []struct {
		stmt  string
		bit   func(x, y, t byte) bool
		guard func(x, y, t byte) bool
		reuse bool
	}{
		{"q=(q<<1)|(x<t);", func(x, y, t byte) bool { return x < t }, nil, false},
		{"q=(q<<1)^((unsigned char)(x+y)<t);", func(x, y, t byte) bool { return x+y < t }, nil, false},
		{"q=(q<<1)+((unsigned char)(x-y)>=t);", func(x, y, t byte) bool { return x-y >= t }, nil, false},
		{"if(x<y)return; q=(q<<1)|((unsigned char)(x-y)>=t);", func(x, y, t byte) bool { return x-y >= t }, func(x, y, t byte) bool { return x < y }, true},
		{"if(x<y)return; q=(q<<1)|((unsigned char)(x-t)>=y);", func(x, y, t byte) bool { return x-t >= y }, func(x, y, t byte) bool { return x < y }, false},
		{"if(x>=y || t) q=(q<<1)|((unsigned char)(x-y)>=t); else return;", func(x, y, t byte) bool { return x-y >= t }, func(x, y, t byte) bool { return x < y && t == 0 }, false},
	} {
		t.Run(tc.stmt, func(t *testing.T) {
			m := buildTestImage(t, fmt.Sprintf(src, tc.stmt))
			if tc.reuse && strings.Count(m.out.Listing, "SUBB") != 2 {
				t.Fatalf("expected guard difference reuse\n%s", m.out.Listing)
			}
			values := []byte{0, 1, 2, 127, 128, 254, 255}
			for _, x := range values {
				for _, y := range values {
					for _, z := range values {
						m.start()
						m.write("a", uint64(x))
						m.write("b", uint64(y))
						m.write("c", uint64(z))
						m.write("z", 0x81ff)
						m.until("@halt")
						want := uint64(0x03fe)
						if tc.bit(x, y, z) {
							want++
						}
						if tc.guard != nil && tc.guard(x, y, z) {
							want = 0x81ff
						}
						if got := m.read("z"); got != want {
							t.Fatalf("%d %d %d got %x want %x", x, y, z, got, want)
						}
					}
				}
			}
		})
	}
}

func TestExtractShiftedByte(t *testing.T) {
	for n := 2; n <= 6; n++ {
		m := buildTestImage(t, fmt.Sprintf(`volatile unsigned a; volatile unsigned char z;
			void main(void){ z=(a+37u)>>%d; }`, n))
		if strings.Contains(m.out.Listing, "DJNZR0 main.") {
			t.Fatalf("shift %d uses a loop\n%s", n, m.out.Listing)
		}
		for x := uint64(0); x <= 65535; x += 73 {
			m.start()
			m.write("a", x)
			m.until("@halt")
			if got, want := m.read("z"), (uint64(uint16(x+37))>>n)&255; got != want {
				t.Fatalf("%x >> %d got %x want %x", x, n, got, want)
			}
		}
	}
}
