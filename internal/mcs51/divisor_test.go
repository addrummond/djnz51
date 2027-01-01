package mcs51

import (
	"fmt"
	"strings"
	"testing"
)

func TestSmallDivisorFrame(t *testing.T) {
	for _, typ := range []struct {
		t string
		n int
	}{{"unsigned int", 2}, {"unsigned long", 4}} {
		for _, op := range []string{"/", "%"} {
			build := func(rhs string) Output {
				src := fmt.Sprintf("%s x; %s y; void main(){y=x%s%s;}", typ.t, typ.t, op, rhs)
				out, err := Compile([]byte(src), false)
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			small, large := build("10"), build("129")
			if !strings.Contains(small.Listing, ".shortdiv") || strings.Contains(large.Listing, ".shortdiv") ||
				small.Map.Frames["main"] != 0 || large.Map.Frames["main"] != typ.n || len(small.Image) >= len(large.Image) {
				t.Fatalf("unexpected %s %s literal lowering: small %d bytes, frame %d; large %d bytes, frame %d", typ.t, op, len(small.Image), small.Map.Frames["main"], len(large.Image), large.Map.Frames["main"])
			}
		}
	}
}

func TestSmallDivisorResults(t *testing.T) {
	for _, typ := range []struct {
		t string
		n int
	}{{"unsigned int", 2}, {"unsigned long", 4}} {
		for _, divisor := range []uint32{1, 3, 10, 127, 128, 129} {
			t.Run(fmt.Sprintf("%s/%d", typ.t, divisor), func(t *testing.T) {
				src := fmt.Sprintf(`
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 %s x;
 %s q;
 %s r;
 unsigned char lane;
 void main(){
   while(true){
     if(command==3){while(true){}}
     x=sample;
     x+=x<<8;
     %s
     q=x/%d;
     r=x%%%d;
     if(lane<%d)response=q>>(lane*8);
     else if(lane<%d)response=r>>((lane-%d)*8);
     else response=x>>((lane-%d)*8);
     ++lane;
     if(lane==%d)lane=0;
   }
 }
 `, typ.t, typ.t, typ.t, map[int]string{4: "x+=x<<16;"}[typ.n], divisor, divisor, typ.n, 2*typ.n, typ.n, 2*typ.n, 3*typ.n)
				out, err := Compile([]byte(src), false)
				if err != nil {
					t.Fatal(err)
				}
				var in, want []byte
				for _, sample := range []byte{0, 1, 2, 3, 9, 10, 127, 128, 254, 255} {
					x := uint32(sample) * 0x0101
					if typ.n == 4 {
						x |= x << 16
					}
					for _, v := range []uint32{x / divisor, x % divisor, x} {
						for k := range typ.n {
							in = append(in, sample)
							want = append(want, byte(v>>(8*k)))
						}
					}
				}
				runStorage(t, src, out, in, want)
			})
		}
	}
}

func TestSignedDivision(t *testing.T) {
	const src = `
	volatile unsigned char command; volatile unsigned char sample; volatile unsigned char response;
	unsigned char lane; unsigned char digit;
	int x; int y; int q; int r;
	void main(){
		while(true){
			if(command==3){while(true){}}
			x=(int)((unsigned int)sample<<8);
			y=3;
			if(sample&1)y=-3;
			if(sample==128)y=-32767-1;
			q=x/y;
			r=x%y;
			if(lane==0)response=q;
			if(lane==1)response=q>>8;
			if(lane==2)response=r;
			if(lane==3)response=r>>8;
			x+=7;
			if(lane==4)response=x%8;
			digit=x%10;
			x=x/10;
			if(lane==5)response=digit;
			if(lane==6)response=x;
			if(lane==7)response=x>>8;
			lane=(lane+1)&7;
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var in, want []byte
	for _, b := range []byte{0, 1, 2, 127, 128, 129, 130, 255} {
		x, y := int(int16(b)<<8), 3
		if b&1 != 0 {
			y = -3
		}
		if b == 128 {
			y = -32768
		}
		q, r := x/y, x%y
		x += 7
		for _, v := range []int{q, q >> 8, r, r >> 8, x % 8, x % 10, x / 10, (x / 10) >> 8} {
			in = append(in, b)
			want = append(want, byte(v))
		}
	}
	runStorage(t, src, out, in, want)
}

func TestPromotedByteDivision(t *testing.T) {
	const src = `
	volatile unsigned char command; volatile unsigned char sample; volatile unsigned char response;
	unsigned char q; unsigned char r; unsigned char y;
	void main(){
		while(true){
			if(command==3){while(true){}}
			y=3;
			q=sample/y;
			r=sample%10;
			response=q+r;
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.Listing, "DIVAB") != 2 {
		t.Fatal(out.Listing)
	}
	runStorage(t, src, out, []byte{0, 2, 3, 128, 255}, []byte{0, 2, 4, 50, 90})
}

func TestSignedDivisionAvoidsUnsignedFusion(t *testing.T) {
	for _, store := range []string{"digit=x%10;", "buf[1]=48+(x%10)*2;"} {
		src := "int x; unsigned char digit; unsigned char buf[2]; void main(){" + store + "x=x/10;}"
		out, err := Compile([]byte(src), false)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.Listing, ".divide") {
			t.Errorf("unsigned fusion for %s", src)
		}
	}
}

func TestDivisionAcrossDigitCall(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 unsigned char digit(unsigned char d){return 3*d+1;}
 unsigned char format(unsigned long v){
 unsigned char sum=0;
 do {sum+=digit(v%10); v/=10;} while(v);
 return sum;
 }
 void main(){while(1){
 if(command==3){while(1){}}
 response=format(sample*0x01010101UL);
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Listing, ".divide") {
		t.Error("expected a shared division loop")
	}
	in := []byte{0, 1, 9, 10, 33, 128, 192, 255}
	var want []byte
	for _, v := range in {
		var sum byte
		for _, d := range fmt.Sprint(uint32(v) * 0x01010101) {
			sum += 3*byte(d-'0') + 1
		}
		want = append(want, sum)
	}
	runStorage(t, src, out, in, want)
}

func TestWordDivisionPrefix(t *testing.T) {
	for _, tc := range []struct {
		name, typ, expr string
		width           divisorWidth
		divisor         func(int) int
	}{
		{"literal", "unsigned", "981u", wordDivisor, func(int) int { return 981 }},
		{"byte", "unsigned", "b | 1u", byteDivisor, func(b int) int { return b | 1 }},
		{"word", "unsigned", "256u + b", wordDivisor, func(b int) int { return 256 + b }},
		{"boundary", "unsigned", "b + 1u", unknownDivisor, func(b int) int { return b + 1 }},
		{"negative byte", "int", "b - 255", byteDivisor, func(b int) int { return b - 255 }},
		{"negative word", "int", "-256 - b", wordDivisor, func(b int) int { return -256 - b }},
		{"negative boundary", "int", "-1 - b", unknownDivisor, func(b int) int { return -1 - b }},
		{"minimum", "int", "-32767 - 1", wordDivisor, func(int) int { return -32768 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf(`
volatile unsigned char command, sample, response;
unsigned char lane;
void main(void) {
    while (1) {
        if (command == 3) while (1) {}
        unsigned char b = sample;
        %s x = 30000 - b;
        %s q = x / (%s);
        %s r = x %% (%s);
        unsigned v = lane < 2 ? q : r;
        response = lane & 1 ? v >> 8 : v;
        lane = (lane + 1) & 3;
    }
}`, tc.typ, tc.typ, tc.expr, tc.typ, tc.expr)
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.Listing, ".low") != (tc.width == unknownDivisor) || strings.Contains(out.Listing, "DIVAB") != (tc.width != wordDivisor) {
				t.Fatal(out.Listing)
			}
			var in, want []byte
			for _, b := range []int{0, 1, 127, 128, 254, 255} {
				x, y := 30000-b, tc.divisor(b)
				if y == 0 {
					continue
				}
				q, r := x/y, x%y
				in = append(in, byte(b), byte(b), byte(b), byte(b))
				want = append(want, byte(q), byte(q>>8), byte(r), byte(r>>8))
			}
			runStorage(t, src, out, in, want)
		})
	}
}
