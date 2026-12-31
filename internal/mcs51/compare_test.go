package mcs51

import (
	"strings"
	"testing"
)

func TestLiteralComparisonLanes(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response;
	volatile unsigned long word;
	void main() {
		for (;;) {
			if (command == 3) { for (;;) {} }
			word = (unsigned long)sample << 16;
			if (0x10000UL == word) response = 1;
			else if (word == 0) response = 2;
			else if (word != 0xff0000UL) response = 3;
			else response = 4;
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Listing, "XRLI [0]") {
		t.Fatal(out.Listing)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 254, 255}, []byte{2, 1, 3, 3, 4})
}

func TestOrderedLiteralBoundaries(t *testing.T) {
	const src = `
	volatile unsigned char command,sample,response;
	volatile long s;
	volatile unsigned int u;
	void main(){while(1){
		if(command==3){while(1){}}
		s=(long)((unsigned long)sample<<24);
		u=(unsigned int)sample<<8;
		response=(s>=-16777216L)+2*(s<=0L)+4*(s>16777215L)+8*(u<0x8000U)
			+16*(u>0U)+32*(u<=65535U)+64*(s<2147483647L)+128*(u>=0U);
	}}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var in, want [256]byte
	for k := range in {
		in[k] = byte(k)
		s := int32(k) << 24
		want[k] = 224
		if s >= -16777216 {
			want[k]++
		}
		if s <= 0 {
			want[k] += 2
		}
		if s > 16777215 {
			want[k] += 4
		}
		if k < 128 {
			want[k] += 8
		}
		if k > 0 {
			want[k] += 16
		}
	}
	runStorage(t, src, out, in[:], want[:])
}

func TestPromotedSumBranch(t *testing.T) {
	const src = `
    volatile unsigned char command,sample,response;
    unsigned char above(unsigned char x, unsigned char y) {
        if (x > y + 2) return 11;
        return 22;
    }
    void main(void) {
        for (;;) {
            if (command == 3) for (;;) {}
            response=above(255,sample);
        }
    }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var in, want [256]byte
	for j := range in {
		in[j] = byte(j)
		want[j] = 22
		if j+2 < 255 {
			want[j] = 11
		}
	}
	runStorage(t, src, out, in[:], want[:])
}
