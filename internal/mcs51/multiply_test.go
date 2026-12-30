package mcs51

import (
	"strings"
	"testing"
)

func TestOctetProductSize(t *testing.T) {
	build := func(rhs string) Output {
		out, err := Compile([]byte("volatile unsigned long x,y; void main(){y=x*"+rhs+";}"), false)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	small, wide := build("255UL"), build("57333UL")
	if strings.Count(small.Listing, "MULAB") != 4 || len(small.Image) >= len(wide.Image) || small.Map.Frames["main"] >= wide.Map.Frames["main"] {
		t.Fatalf("octet product %d bytes, frame %d, wide product %d bytes, frame %d\n%s", len(small.Image), small.Map.Frames["main"], len(wide.Image), wide.Map.Frames["main"], small.Listing)
	}
}

func TestOctetProducts(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 volatile unsigned long x;
 unsigned long y;
 unsigned int z;
 unsigned char lane;
 void main(){
 while(1){
 if(command==3){while(1){}}
 x=0xff01ffffUL;
 y=sample*x;
 z=(unsigned int)x*sample;
 if(lane<4)response=y>>(lane*8);
 else if(lane<6)response=z>>((lane-4)*8);
 else if(lane==6)response=(x*2UL)>>16;
 else response=(x*255UL)>>24;
 lane=(lane+1)&7;
 }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	x := uint32(0xff01ffff)
	for _, b := range []byte{0, 1, 2, 127, 128, 253, 254, 255} {
		y := x * uint32(b)
		for _, r := range []uint32{y, y >> 8, y >> 16, y >> 24, y, y >> 8, (x * 2) >> 16, (x * 255) >> 24} {
			inputs = append(inputs, b)
			want = append(want, byte(r))
		}
	}
	runStorage(t, src, out, inputs, want)
}

func TestWordProducts(t *testing.T) {
	for _, typ := range []string{"unsigned", "unsigned __int24", "unsigned long"} {
		t.Run(typ, func(t *testing.T) {
			m := buildTestImage(t, "volatile unsigned a,b; volatile "+typ+" z; void main(void){ z=("+typ+")a*b; }")
			n := len(m.slot("z"))
			mask := uint64(1)<<(8*n) - 1
			if strings.Count(m.out.Listing, "MULAB") != min(n+1, 4) {
				t.Fatalf("unexpected partial products\n%s", m.out.Listing)
			}
			values := []uint64{0, 1, 0xff, 0x100, 0x101, 0x7fff, 0x8000, 0x81fe, 0xff00, 0xfffe, 0xffff}
			for _, a := range values {
				for _, b := range values {
					m.start()
					m.write("a", a)
					m.write("b", b)
					m.until("@halt")
					if got, want := m.read("z"), a*b&mask; got != want {
						t.Fatalf("%x * %x = %x, want %x", a, b, got, want)
					}
				}
			}
		})
	}
}
