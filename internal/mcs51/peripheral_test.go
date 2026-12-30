package mcs51

import (
	"strings"
	"testing"
)

func TestBitBranches(t *testing.T) {
	for _, tt := range []struct {
		op         string
		pc, target int
		want       []byte
	}{
		{"JB", 0x100, 0x83, []byte{0x20, 0x92, 0x80}},
		{"JNB", 0x100, 0x182, []byte{0x30, 0x92, 0x7f}},
		{"JB", 0x7fb, 0x923, []byte{0x30, 0x92, 2, 0x21, 0x23}},
		{"JNB", 0x7fa, 0x923, []byte{0x20, 0x92, 3, 0x02, 0x09, 0x23}},
	} {
		var a Asm
		a.Org(tt.pc)
		a.Jump(tt.op, "target", 0x92)
		a.Org(tt.target)
		a.Label("target")
		img, _, _, err := a.Build()
		if err != nil {
			t.Fatal(err)
		}
		for j, b := range tt.want {
			if img[uint32(tt.pc+j)] != b {
				t.Fatalf("%s at %#x: %x, want %x", tt.op, tt.pc, img, tt.want)
			}
		}
	}
}

func TestBitTransfers(t *testing.T) {
	const src = `
	volatile unsigned char command,sample,response;
	[[djnz51::sfr(0x90)]] volatile unsigned char P;
	[[djnz51::sbit(P, 2)]] volatile bool b;
	[[djnz51::sbit(P, 3)]] volatile bool c;
	void main() {
		while(1) {
			if(command==3){while(1){}}
			P=sample;
			c=b;
			b=!c;
			if(!b) P|=1;
			else P&=~1;
			if((P&128)==128) P^=2;
			response=P;
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"MOVCBIT [146]", "MOVBITC [147]", "CPLC", "MOVBITC [146]", "JB main.", "JNB main."} {
		if !strings.Contains(out.Listing, s) {
			t.Fatalf("missing %s: %s", s, out.Listing)
		}
	}
	var in, want [256]byte
	for i := range in {
		in[i] = byte(i)
		v := byte(i) &^ 13
		if i&4 != 0 {
			v |= 9
		} else {
			v |= 4
		}
		if i&128 != 0 {
			v ^= 2
		}
		want[i] = v
	}
	runStorage(t, src, out, in[:], want[:])
}

func TestSFRMaskAccessOrder(t *testing.T) {
	out, err := Compile([]byte("[[djnz51::sfr(0x90)]] volatile unsigned char P;void main(){P|=8;P&=~8;}"), false)
	if err != nil {
		t.Fatal(err)
	}
	// Ports require a normal byte read before each update. A direct
	// ANL/ORL or SETB/CLR could read the output latch.
	start := out.Map.Code["main"]
	for j, b := range []byte{0xe5, 0x90, 0x44, 8, 0xf5, 0x90, 0xe5, 0x90, 0x54, 0xf7, 0xf5, 0x90} {
		if out.Image[uint32(start+j)] != b {
			t.Fatal(out.Listing)
		}
	}
}

func TestControlRegisterMasks(t *testing.T) {
	out, err := Compile([]byte("[[djnz51::sfr(0xa8)]] volatile unsigned char IE; void main(){IE|=3;IE&=~8;IE^=4;}"), false)
	if err != nil {
		t.Fatal(err)
	}
	for i, b := range []byte{0x43, 0xa8, 3, 0xc2, 0xab, 0xb2, 0xaa} {
		if out.Image[uint32(out.Map.Code["main"]+i)] != b {
			t.Fatal(out.Listing)
		}
	}
}
