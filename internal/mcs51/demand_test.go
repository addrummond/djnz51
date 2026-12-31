package mcs51

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestSamplePacket(t *testing.T) {
	src, err := os.ReadFile("../../benchmarks/sample_packet.c")
	if err != nil {
		t.Fatal(err)
	}
	m := buildTestImage(t, string(src))
	for x := range uint64(65536) {
		m.start()
		m.write("sample", x&255)
		m.write("incoming", x)
		m.until("@halt")
		if out, decoded := m.read("outgoing"), m.read("decoded"); out != x%128*512 || decoded != x/512 {
			t.Fatalf("input %#x: packet %#x, decoded %#x", x, out, decoded)
		}
	}
}

func TestConstantShiftAcrossBytes(t *testing.T) {
	for _, tc := range []struct {
		typ   string
		width int
	}{
		{"unsigned", 16}, {"unsigned __int24", 24},
		{"unsigned long", 32}, {"unsigned long long", 64},
	} {
		mask := uint64(1)<<tc.width - 1
		for k := 8; k < tc.width; k++ {
			m := buildTestImage(t, fmt.Sprintf(`
volatile %[1]s input, left, right;
volatile unsigned char field, low;
void main(void) {
	left = input << %[2]d;
	right = input >> %[2]d;
	field = input >> %[2]d;
	low = input << %[2]d;
}`, tc.typ, k))
			for _, bits := range []uint64{0, 1, 255, 256, 0x81fe1234a5c37b19, mask / 2, mask} {
				x := bits & mask
				m.start()
				m.write("input", x)
				m.write("low", 255)
				m.until("@halt")
				for name, want := range map[string]uint64{
					"left": x << k & mask, "right": x >> k,
					"field": x >> k & 255, "low": 0,
				} {
					if got := m.read(name); got != want {
						t.Fatalf("%s %s(%#x, %d): got %#x, want %#x", tc.typ, name, x, k, got, want)
					}
				}
			}
		}
	}
}

func TestPromotedOctets(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 volatile unsigned char y;
 volatile unsigned int z;
 unsigned char lane;
 void main(){
 while(1){
 if(command==3){while(1){}}
 y=183;
 z=(unsigned int)sample*(unsigned int)y;
 if(lane==0)response=z>>8;
 if(lane==1)response=sample/y + sample%y;
 if(lane==2)response=sample>=y;
 if(lane==3)response=(sample+y)>>1;
 if(lane==4)response=(sample<<2) ^ (y>>2);
 if(lane==5)response=((signed char)sample)<0;
 if(++lane==6)lane=0;
 }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Listing, "MULAB") || !strings.Contains(out.Listing, "DIVAB") {
		t.Fatal(out.Listing)
	}
	var inputs, want []byte
	for _, v := range []int{0, 1, 127, 128, 182, 183, 184, 255} {
		for _, r := range []int{v * 183 >> 8, v/183 + v%183, v / 183, (v + 183) >> 1, (v << 2) ^ (183 >> 2), v >> 7} {
			inputs = append(inputs, byte(v))
			want = append(want, byte(r))
		}
	}
	runStorage(t, src, out, inputs, want)
}

func TestShiftLanes(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 unsigned char lane;
 unsigned char buf[4];
 void main(){
 while(1){
 if(command==3){while(1){}}
 long x=(long)((unsigned long)sample<<24)|0x012345L;
 buf[((unsigned long)sample*3UL)&3]=((x>>16)+sample)*257UL;
 if(lane==0)response=buf[(sample*3)&3];
 if(lane==1)response=x>>24;
 if(lane==2)response=(x>>16)>>16;
 if(lane==3)response=(x>>1)>>16;
 if(lane==4)response=(x<<8)>>24;
 if(lane==5)response=(sample>>1)<<7;
 if(++lane==6)lane=0;
 }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for _, v := range []int32{0, 1, 127, 128, 182, 183, 184, 255} {
		x := v<<24 | 0x012345
		for _, r := range []int32{((x >> 16) + v) * 257, x >> 24, (x >> 16) >> 16, (x >> 1) >> 16, (x << 8) >> 24, (v >> 1) << 7} {
			inputs = append(inputs, byte(v))
			want = append(want, byte(r))
		}
	}
	runStorage(t, src, out, inputs, want)
}

func TestHighByteRightShift(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 unsigned char lane;
 void main(){
 while(1){
 if(command==3){while(1){}}
 unsigned int u=((unsigned int)sample<<8)|255;
 if(lane==0)response=(int)u>>10;
 if(lane==1)response=u>>10;
 if(lane==2)response=(int)u>>13;
 if(lane==3)response=(int)u>>15;
 if(++lane==4)lane=0;
 }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Listing, ".shift") {
		t.Fatal(out.Listing)
	}
	var inputs, want []byte
	for v := range 256 {
		x := int16(v<<8 | 255)
		for _, r := range []int16{x >> 10, int16(uint16(x) >> 10), x >> 13, x >> 15} {
			inputs = append(inputs, byte(v))
			want = append(want, byte(r))
		}
	}
	runStorage(t, src, out, inputs, want)
}

func TestMaskedWordOperations(t *testing.T) {
	m := buildTestImage(t, `
volatile unsigned long x,y,left,right,sum,diff,sticky,fields;
volatile unsigned char top,less;
void main(void) {
    unsigned long a=x, b=y;
    left=a<<7;
    right=a>>15;
    top=a>>23;
    sum=a+(b<<23);
    diff=a-(b<<8);
    fields=(a&0xff00ff00UL) ^ (unsigned char)b;
    less=0;
    if ((a&0x7f00ff81UL)<(b&0x7f00ff81UL)) less=1;
    a=(a>>1)|(a&1);
    sticky=a;
}`)
	values := []uint32{0, 1, 2, 127, 128, 255, 0xffff, 0x12345678, 0x7fffffff, 0x80000000, 0xffffffff}
	for _, a := range values {
		for _, b := range values {
			m.start()
			m.write("x", uint64(a))
			m.write("y", uint64(b))
			m.until("@halt")
			var less uint32
			if a&0x7f00ff81 < b&0x7f00ff81 {
				less = 1
			}
			for name, want := range map[string]uint32{
				"left": a << 7, "right": a >> 15, "top": a >> 23 & 255,
				"sum": a + (b << 23), "diff": a - (b << 8), "fields": a&0xff00ff00 ^ (b & 255),
				"sticky": a>>1 | a&1, "less": less,
			} {
				if got := m.read(name); got != uint64(want) {
					t.Fatalf("%s(%x,%x) got %x want %x", name, a, b, got, want)
				}
			}
		}
	}
}

func TestCursorDemand(t *testing.T) {
	// The first load feeds both a dereference and the next cursor value.
	// Returning the advanced address makes its tag observable too.
	for _, tc := range []struct {
		name             string
		space            spaceMask
		escape, volatile bool
		want             int
	}{
		{"internal", internalSpace, false, false, 1},
		{"external", externalSpace, false, false, 1},
		{"wide", externalSpace | wideExternal, false, false, 2},
		{"code", codeSpace, false, false, 2},
		{"mixed", anySpace, false, false, 2},
		{"escape", internalSpace, true, false, 2},
		{"volatile", internalSpace, false, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := ir.Func{Params: []ir.Type{ir.Uint}, Locals: []ir.Global{{Name: "cursor", Type: ir.Uint, Volatile: tc.volatile}},
				Temps: []ir.Type{ir.Uint, ir.Uint, ir.Uint, ir.Uint, ir.Byte, ir.Uint, ir.Byte},
				Code: []ir.Inst{
					{Op: ir.OpParam, Dst: 0},
					{Op: ir.OpStore, Name: "cursor", X: 0},
					{Op: ir.OpLoad, Name: "cursor", Dst: 1},
					{Op: ir.OpConst, Dst: 2, Value: 2},
					{Op: ir.OpAdd, Dst: 3, X: 1, Y: 2},
					{Op: ir.OpStore, Name: "cursor", X: 3},
					{Op: ir.OpIndLoad, Dst: 4, X: 1},
					{Op: ir.OpLoad, Name: "cursor", Dst: 5},
					{Op: ir.OpIndLoad, Dst: 6, X: 5},
					{Op: ir.OpRet, X: 6},
				}, Ret: ir.Byte}
			if tc.escape {
				f.Code[9].X = 5
				f.Ret = ir.Uint
			}
			d := placedDemand(f, nil, map[int]spaceMask{6: tc.space, 8: tc.space})
			if d.need[3] != tc.want {
				t.Fatalf("cursor update needs %d bytes, want %d", d.need[3], tc.want)
			}
		})
	}
}
