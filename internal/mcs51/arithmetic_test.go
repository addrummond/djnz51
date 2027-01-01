package mcs51

import (
	"fmt"
	"strings"
	"testing"
)

func TestWideOperations(t *testing.T) {
	for _, tc := range []struct {
		name, statement string
		result          func(uint32, uint32) uint32
	}{
		{"divide", "z=x/y;", func(x, y uint32) uint32 { return x / y }},
		{"modulo", "z=x%y;", func(x, y uint32) uint32 { return x % y }},
		{"product", "z=x*y;", func(x, y uint32) uint32 { return x * y }},
		{"mask", "z=((x-y) & 0xff00ffffUL) + y;", func(x, y uint32) uint32 { return (x-y)&0xff00ffff + y }},
		{"signed", "z=(0-1)+x;", func(x, y uint32) uint32 { return x - 1 }},
		{"compare", "if(x>y){z=1;}else{z=0;} if(x==0xfedcba98UL){z+=2;}", func(x, y uint32) uint32 {
			var z uint32
			if x > y {
				z++
			}
			if x == 0xfedcba98 {
				z += 2
			}
			return z
		}},
		{"pair", "digit=x%128UL; x=x/128UL; z=(x<<7)+digit;", func(x, y uint32) uint32 { return x }},
		{"word", "u=x; w=y; z=u/w; z=(z<<16)+(u%w);", func(x, y uint32) uint32 { a, b := uint16(x), uint16(y); return uint32(a/b)<<16 + uint32(a%b) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf(`
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned long x;
 unsigned long y;
 unsigned long z;
 unsigned int u;
 unsigned int w;
 unsigned char digit;
 unsigned char offset;
 void main(){
    while(true){
       if(command==3){while(true){}}
       x=0xfedcba98UL + (sample<<0);
       y=1UL + sample;
       if(sample>127){y+=0xff000000UL;}
       %s
       response=z>>offset;
       offset=(offset+8)&31;
    }
 }
 `, tc.statement)
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "pair" && !strings.Contains(out.Listing, ".divide") {
				t.Fatal("missing shared quotient/remainder loop")
			}
			var inputs, want []byte
			for _, b := range []byte{0, 1, 2, 9, 10, 15, 31, 127, 128, 200, 254, 255} {
				x, y := uint32(0xfedcba98)+uint32(b), uint32(b)+1
				if b > 127 {
					y += 0xff000000
				}
				z := tc.result(x, y)
				for k := range 4 {
					inputs = append(inputs, b)
					want = append(want, byte(z>>(8*k)))
				}
			}
			runStorage(t, src, out, inputs, want)
		})
	}
}

func TestByteParameterComparison(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned char x;
 unsigned char check(unsigned char y){
    if(x==y+1){return 1;}
    if(x>y){return 2;}
    return 0;
 }
 void main(){
    while(true){
       if(command==3){while(true){}}
       x=sample+1;
       response=check(sample);
    }
 }
 `
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 127, 254, 255}, []byte{1, 1, 1, 1, 0})
}

func TestDivisionPairBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, qualifier, rest string
		fused                 bool
	}{
		{"same", "", "x=x/10UL;", true},
		{"volatile", "volatile", "x=x/10UL;", false},
		{"different", "", "x=x/11UL;", false},
		{"conditional", "", "if(x){x=x/10UL;}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf("%s unsigned long x; unsigned char digit; void main(){digit=x%%10UL; %s}", tc.qualifier, tc.rest)
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.Listing, ".divide") != tc.fused {
				t.Errorf("unexpected fusion for %s", src)
			}
		})
	}
}

func TestArithmeticSequences(t *testing.T) {
	for _, tc := range []struct {
		name, attr, code string
		want             func(uint32) uint32
	}{
		{"signed pair", "", "long x=((long)b-128L)*65535L; long y=(long)b-129L; if(!y)y=1; long q=x/y; long r=x%y; z=(unsigned long)q^((unsigned long)r<<16);", func(b uint32) uint32 {
			x, y := (int32(b)-128)*65535, int32(b)-129
			if y == 0 {
				y = 1
			}
			return uint32(x/y) ^ uint32(x%y)<<16
		}},
		{"word pair reversed", "", "unsigned x=0xffffu-b; unsigned r=x%(b+1u); unsigned q=x/(b+1u); z=((unsigned long)q<<16)|r;", func(b uint32) uint32 {
			x, y := 65535-b, b+1
			return (x/y)<<16 | x%y
		}},
		{"changed dividend", "", "unsigned x=0xffffu-b; x=x/(b+1u); unsigned r=x%(b+1u); z=r;", func(b uint32) uint32 { return (65535 - b) / (b + 1) % (b + 1) }},
		{"different divisors", "", "unsigned x=0xffffu-b; unsigned q=x/(b+1u); unsigned r=x%(b+2u); z=q^r;", func(b uint32) uint32 { return (65535-b)/(b+1) ^ (65535-b)%(b+2) }},
		{"mask product", "", "unsigned long x=0xfedcba98UL+b; z=8191UL*x;", func(b uint32) uint32 { return 8191 * (0xfedcba98 + b) }},
		{"partial products", "[[djnz51::hot]]", "unsigned long x=0xfedcba98UL+b; unsigned long y=0x89abcdefUL-b; z=x*y;", func(b uint32) uint32 { return (0xfedcba98 + b) * (0x89abcdef - b) }},
		{"variable shifts", "[[djnz51::hot]]", "unsigned long x=0xfedcba98UL+b; z=(x>>(b&31))^(x<<(b&31));", func(b uint32) uint32 { x := 0xfedcba98 + b; return x>>(b&31) ^ x<<(b&31) }},
		{"odd divisor", "", "unsigned x=b*257u; z=x/(x|1u);", func(b uint32) uint32 { return b & 1 }},
		{"conditional effects", "", "unsigned x=b; z=(++x<b?x:x);", func(b uint32) uint32 { return b + 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf(`volatile unsigned char command, sample, response;
            unsigned char offset;
            %s void main(void){
              while(1){
                if(command==3){while(1){}}
                unsigned b=sample;
                unsigned long z;
                %s
                response=z>>offset;
                offset=(offset+8)&31;
              }
            }`, tc.attr, tc.code)
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "signed pair" && strings.Count(out.Listing, ".bits") != 1 {
				t.Fatal(out.Listing)
			}
			if tc.name == "partial products" && (strings.Contains(out.Listing, ".bits") || !strings.Contains(out.Listing, "MULAB")) {
				t.Fatal(out.Listing)
			}
			var in, want []byte
			for b := uint32(0); b < 256; b++ {
				for j := range 4 {
					in = append(in, byte(b))
					want = append(want, byte(tc.want(b)>>(8*j)))
				}
			}
			runStorage(t, src, out, in, want)
		})
	}
}

func TestVariableDivisionPairBarriers(t *testing.T) {
	for _, tc := range []struct {
		name, qualifier, second string
		fused                   bool
	}{
		{"same", "", "r=x%y;", true},
		{"volatile", "volatile", "r=x%y;", false},
		{"conditional", "", "if(q)r=x%y;", false},
		{"changed divisor", "", "r=x%(y+1);", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf(`volatile int in, divisor, out;
            void main(void){
                %s int x=in;
                int y=divisor;
                int r=0;
                int q=x/y;
                %s
                out=q+r;
            }`, tc.qualifier, tc.second)
			o, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(o.Listing, ".quotient") != tc.fused {
				t.Fatal(o.Listing)
			}
		})
	}
}
