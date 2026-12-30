package mcs51

import (
	"fmt"
	"strings"
	"testing"
)

func TestInt24Arithmetic(t *testing.T) {
	xs := []int64{0, 1, 255, 65535, 0x7fffff, 0x800000, 0xffffff, 0xbcdef0}
	ys := []int64{1, 0xffffff, 257, 65537, 0x800000, 3, 0x7fffff, 0xffff01}
	initializer := func(values []int64) string {
		var literals []string
		for _, v := range values {
			literals = append(literals, fmt.Sprintf("0x%xUL", v))
		}
		return strings.Join(literals, ",")
	}
	signed := func(x int64) int64 { return x << 40 >> 40 }
	for _, tc := range []struct {
		op   string
		sign bool
		eval func(int64, int64) int64
	}{
		{"x+y", false, func(x, y int64) int64 { return x + y }},
		{"x-y", false, func(x, y int64) int64 { return x - y }},
		{"x*y", false, func(x, y int64) int64 { return x * y }},
		{"x/y", false, func(x, y int64) int64 { return x / y }},
		{"x%y", false, func(x, y int64) int64 { return x % y }},
		{"x/y", true, func(x, y int64) int64 { return x / y }},
		{"x%y", true, func(x, y int64) int64 { return x % y }},
		{"x >> (y & 15)", true, func(x, y int64) int64 { return x >> (y & 15) }},
		{"x << (y & 15)", false, func(x, y int64) int64 { return x << (y & 15) }},
		{"x < y", true, func(x, y int64) int64 {
			if x < y {
				return 1
			}
			return 0
		}},
	} {
		typ := "unsigned __int24"
		if tc.sign {
			typ = "signed __int24"
		}
		t.Run(typ+" "+tc.op, func(t *testing.T) {
			src := fmt.Sprintf(`
 typedef %s T;
 volatile unsigned char command,sample,response;
 volatile unsigned __int24 xs[8]={%s};
 volatile unsigned __int24 ys[8]={%s};
 volatile T results[8];
 T apply(T x,T y){return %s;}
 void main(void){
    while(1){
     if(command==3){while(1){}}
     unsigned char i=sample & 7;
     results[i]=apply(xs[i],ys[i]);
     unsigned long r=results[i];
     response=r>>(sample & 24);
    }
 }`, typ, initializer(xs), initializer(ys), tc.op)
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			var inputs, want []byte
			for i, x := range xs {
				y := ys[i]
				if tc.sign {
					x, y = signed(x), signed(y)
				}
				r := tc.eval(x, y) & 0xffffff
				if tc.sign {
					r = signed(r)
				}
				// Read the fourth byte too, to check sign or zero extension.
				for shift := 0; shift < 32; shift += 8 {
					inputs = append(inputs, byte(i+shift))
					want = append(want, byte(r>>shift))
				}
			}
			runStorage(t, src, out, inputs, want)
		})
	}
}
