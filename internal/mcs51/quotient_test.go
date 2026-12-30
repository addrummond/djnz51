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
