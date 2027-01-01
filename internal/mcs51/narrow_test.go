package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestCarrySum(t *testing.T) {
	for _, tc := range []struct {
		expr string
		size int
		op   string
	}{
		{"(a+b)>>1", 7, "RRC"},
		{"(a+b)/2", 7, "RRC"},
		{"(a+b)>255", 8, "RLC"},
		{"(a+b)<256", 9, "CPLC"},
		{"(a+b)>>8", 8, "RLC"},
	} {
		src := "volatile unsigned char a,b,r;void main(){for(;;){r=" + tc.expr + ";}}"
		out, err := Compile([]byte(src), false)
		if err != nil {
			t.Fatal(err)
		}
		if out.Map.FunctionBytes["main"] != tc.size+2 || !strings.Contains(out.Listing, tc.op) {
			t.Errorf("%s:\n%s", tc.expr, out.Listing)
		}
	}
	const src = `volatile unsigned char command,sample,response,a,b;
 unsigned char avg(unsigned char x,unsigned char y){return (x+y)/2;}
 void main(){for(;;){
 if(command==3){for(;;){}}
 a=sample; b=183;
 unsigned char r=avg(a,b);
 r^=(a+b)>>1;
 r+=((a+b)>255);
 r+=((a+b)<256)*2;
 if(a+b>=256)r+=4;
 if(a+b<=255)r+=8;
 response=r;
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for _, n := range []int{0, 1, 71, 72, 73, 74, 127, 128, 254, 255} {
		inputs = append(inputs, byte(n))
		if n+183 > 255 {
			want = append(want, 5)
		} else {
			want = append(want, 10)
		}
	}
	runStorage(t, src, out, inputs, want)
}

func TestGuardedByteDivision(t *testing.T) {
	for _, tc := range []struct {
		name, decl, guard string
		narrow            bool
	}{
		{"both edges", "int x=input;", "if(x<0 || x>=256)return 0;", true},
		{"reversed", "int x=input;", "if(0>x || 255<x)return 0;", true},
		{"signed upper only", "int x=input;", "if(x>=256)return 0;", false},
		{"signed lower only", "int x=input;", "if(x<0)return 0;", false},
		{"unsigned", "unsigned int x=input;", "if(x>255)return 0;", true},
		{"truncation", "unsigned int x=input;", "if((unsigned char)x>127)return 0;", false},
		{"volatile", "volatile unsigned int x=input;", "if(x>255)return 0;", false},
		{"overwritten", "unsigned int x=input;", "if(x>255)return 0;x=input;", false},
		{"join", "unsigned int x=input;", "if(x<=255){if(input)return 0;}", false},
		{"loop", "unsigned int x=input;", "if(x>255)return 0;while(input){x=input;}", false},
		{"call", "unsigned int x=input;", "if(x>255)return 0;touch();", false},
		{"address taken", "unsigned int x=input;", "if(x>255)return 0;set(&x);", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `volatile unsigned int input;
 void touch(){input=1025;}
 void set(unsigned int *p){*p=1025;}
 unsigned int calc(void){` + tc.decl + tc.guard + `return x/3;}
 void main(){input=calc();}`
			p, err := ir.Parse([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range p.Funcs {
				if f.Name != "calc" {
					continue
				}
				d := byteDemand(f, scalarBounds(p))
				for _, i := range f.Code {
					if i.Op == ir.OpDiv {
						if d.bytePair(i) != tc.narrow {
							t.Errorf("byte division = %t", d.bytePair(i))
						}
						return
					}
				}
			}
			t.Fatal("missing division")
		})
	}
}

func TestSignedByteRanges(t *testing.T) {
	const src = `volatile unsigned char command,sample,response;
 volatile signed char other;
 void main(){for(;;){
 if(command==3){for(;;){}}
 signed char s=(signed char)sample;
 other=-37;
 unsigned char r=0;
 if(s<other)r|=1;
 if(s>=-3)r|=2;
 if(s==-128)r|=4;
 if(s>127)r|=8;
 if(s==255)r|=16;
 if(s<sample)r|=32;
 if(s>=0 && s/3>28)r|=64;
 response=r;
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Listing, "DIVAB") {
		t.Fatal(out.Listing)
	}
	var inputs, want []byte
	for i := 0; i < 256; i++ {
		s := int(int8(i))
		var r byte
		if s < -37 {
			r |= 1
		}
		if s >= -3 {
			r |= 2
		}
		if s == -128 {
			r |= 4
		}
		if s < i {
			r |= 32
		}
		if s >= 0 && s/3 > 28 {
			r |= 64
		}
		inputs = append(inputs, byte(i))
		want = append(want, r)
	}
	runStorage(t, src, out, inputs, want)
}

// Cover the full 0..510 sum range, including carry transitions, both
// rotation directions and cases where both operands must be read.
func TestNineBitShifts(t *testing.T) {
	const src = `volatile unsigned char command,sample,response,a,b;
 unsigned char odd;
 void main(){for(;;){
  if(command==3){for(;;){}}
  a=sample;
  b=odd?255:0;
  odd^=1;
  unsigned char r=(a+b)>>1;
  unsigned char t=(a+b)/4; r^=t;
  t=(a+b)>>3; r^=t;
  t=(a+b)>>4; r^=t;
  t=(a+b)>>5; r^=t;
  t=(a+b)>>6; r^=t;
  t=(a+b)>>7; r^=t;
  t=(a+b)>>8; r^=t;
  t=(a+1)/2; r+=t;
  response=r;
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for n := 0; n < 256; n++ {
		for _, b := range []int{0, 255} {
			var r byte
			for shift := 1; shift <= 8; shift++ {
				r ^= byte((n + b) >> shift)
			}
			inputs = append(inputs, byte(n))
			want = append(want, r+byte((n+1)/2))
		}
	}
	runStorage(t, src, out, inputs, want)
}

func TestGuardedQuotient(t *testing.T) {
	const src = `volatile unsigned char command,sample,response;
 void main(){for(;;){
  if(command==3){for(;;){}}
  int x=(int)sample*3-21;
  if(x>=0 && x<256)response=x/7;
  else response=199;
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Listing, "DIVAB") {
		t.Fatal(out.Listing)
	}
	var inputs, want []byte
	for n := 0; n < 256; n++ {
		x := n*3 - 21
		got := 199
		if x >= 0 && x < 256 {
			got = x / 7
		}
		inputs = append(inputs, byte(n))
		want = append(want, byte(got))
	}
	runStorage(t, src, out, inputs, want)
}

func TestPlacedAddressDemand(t *testing.T) {
	f := ir.Func{Temps: []ir.Type{ir.Uint, ir.Uint, ir.Uint, ir.Byte}, Code: []ir.Inst{
		{Op: ir.OpLoad, Name: "base", Dst: 0},
		{Op: ir.OpLoad, Name: "offset", Dst: 1},
		{Op: ir.OpAdd, X: 0, Y: 1, Dst: 2},
		{Op: ir.OpIndLoad, X: 2, Dst: 3},
		{Op: ir.OpIndStore, X: 3, Y: 2},
		{Op: ir.OpNop}, {Op: ir.OpRet, X: -1},
	}}
	for _, space := range []spaceMask{0, internalSpace, externalSpace, codeSpace, internalSpace | externalSpace} {
		d := placedDemand(f, nil, map[int]spaceMask{3: space, 4: space})
		want := 2
		if space == internalSpace || space == externalSpace {
			want = 1
		}
		if d.need[2] != want || d.need[1] != want {
			t.Errorf("space %d: %v", space, d.need)
		}
	}
	f.Code[5] = ir.Inst{Op: ir.OpStore, Name: "escaped", X: 2}
	if d := placedDemand(f, nil, map[int]spaceMask{3: internalSpace, 4: internalSpace}); d.need[2] != 2 {
		t.Fatal(d.need)
	}
}

func TestPromotedIncrementAndBias(t *testing.T) {
	const src = `volatile unsigned char command,sample,response,flag;
	void main(void){for(;;){
		if(command==3){for(;;){}}
		unsigned char x=sample, limit=x^254;
		flag=x&2;
		unsigned char r=((unsigned int)sample * 7 + (flag?256:0))>>3;
		if(x+1<limit) r^=128;
		response=r;
	}}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for i := range 256 {
		r := 7 * i / 8
		if i&2 != 0 {
			r += 32
		}
		if i < 128 {
			r ^= 128
		}
		inputs = append(inputs, byte(i))
		want = append(want, byte(r))
	}
	runStorage(t, src, out, inputs, want)
	if !strings.Contains(out.Listing, ".bias") || !strings.Contains(out.Listing, "ADDI [1]") {
		t.Error(out.Listing)
	}
}

func TestAlignedWordThreshold(t *testing.T) {
	const src = `volatile unsigned char command,sample,response;
 volatile unsigned int word;
 void main(void){for(;;){
 if(command==3){for(;;){}}
 word=((unsigned int)sample<<8)|(sample^255);
 unsigned char r=0;
 if(word>=0x4000)r|=1;
 if(word<0x8000)r|=2;
 if(word>0xfeff)r|=4;
 if(word<=0xff)r|=8;
 response=r;
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for i := range 256 {
		var r byte
		if i >= 64 {
			r |= 1
		}
		if i < 128 {
			r |= 2
		}
		if i == 255 {
			r |= 4
		}
		if i == 0 {
			r |= 8
		}
		inputs = append(inputs, byte(i))
		want = append(want, r)
	}
	runStorage(t, src, out, inputs, want)
	if !strings.Contains(out.Listing, "ADDI [192]") {
		t.Error(out.Listing)
	}
}
