package mcs51

import (
	"fmt"
	"math/bits"
	"strings"
	"testing"
)

const bitRegisters = `
[[djnz51::sfr(0x88)]] volatile unsigned char R;
[[djnz51::sfr(0x89)]] volatile unsigned char M;
[[djnz51::sfr(0x90)]] volatile unsigned char P;
[[djnz51::sbit(R,4)]] volatile bool b;
[[djnz51::sbit(P,4)]] volatile bool pin;
`

func TestBitSpellings(t *testing.T) {
	for _, tc := range []struct {
		op   string
		size int
		src  []string
	}{
		{"MOVDI [136 144]", 3, []string{"R=(1<<7)|(1<<4)", "R=(1UL<<7)+(1UL<<4)"}},
		{"SETBIT [140]", 2, []string{"R|=1<<4", "R=(1UL<<4)|R", "R=(R&~16)|16", "b=1"}},
		{"CLRBIT [140]", 2, []string{"R&=~(1<<4)", "R=0xef&R", "b=0"}},
		{"CPLBIT [140]", 2, []string{"R^=16", "R=16^R", "b=!b", "b^=1", "b=1-b", "b=b==0"}},
		{"ORLDI [136 144]", 3, []string{"R=R|16|128", "R=(R&0x6f)|0x90", "R|=0x90"}},
		{"XRLDI [137 16]", 3, []string{"M^=1<<4", "M=16^M"}},
		{"JNB main.", 6, []string{"if(b)x=1", "if(R&16)x=1", "if((R>>4)&1)x=1", "if((R&16)>>4)x=1"}},
		{"MOVCBIT [140]", 6, []string{"x=b", "x=(R>>4)&1", "x=(R&16)>>4", "x=!!(R&16)", "x=R&16?1:0"}},
		{"MOVBITC [140]", 6, []string{"b=x&8", "b=(x>>3)&1", "b=!!(x&8)"}},
		{"SWAP A", 7, []string{"R=x<<4", "R=(x&3)<<4", "R=(x<<4)&0x30", "R=x>>4"}},
		{"SWAP A", 5, []string{"unsigned char y=x;R=(y<<4)|(y>>4)"}},
		{"MOVAD [144]", 6, []string{"P^=16", "P=16^P", "P=~16&P"}},
		{"MOVCBIT [148]", 5, []string{"pin=!pin", "pin^=1", "pin=1-pin"}},
	} {
		for _, body := range tc.src {
			out, err := Compile([]byte(bitRegisters+"volatile unsigned char x; void main(){for(;;){"+body+";}}"), false)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.Listing, tc.op) || out.Map.FunctionBytes["main"] > tc.size+2 {
				t.Errorf("%s\n%s", body, out.Listing)
			}
		}
	}
}

func TestBitPatternValues(t *testing.T) {
	check := func(body string, want func(byte) byte) {
		t.Helper()
		src := bitRegisters + `volatile unsigned char command,sample,response;
		void main(){for(;;){if(command==3){for(;;){}}
		R=sample;` + body + `;}}`
		out, err := Compile([]byte(src), false)
		if err != nil {
			t.Fatal(err)
		}
		var inputs, expected [256]byte
		for i := range inputs {
			inputs[i] = byte(i)
			expected[i] = want(byte(i))
		}
		runStorage(t, src, out, inputs[:], expected[:])
	}
	for n := range 8 {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			check(fmt.Sprintf("response=(R>>%d)&1", n), func(v byte) byte { return v >> n & 1 })
			check(fmt.Sprintf("response=(R&%d)>>%d", 1<<n, n), func(v byte) byte { return v >> n & 1 })
			check(fmt.Sprintf("response=R<<%d", n), func(v byte) byte { return v << n })
			check(fmt.Sprintf("response=R>>%d", n), func(v byte) byte { return v >> n })
			check(fmt.Sprintf("unsigned char y=R;response=(y<<%d)|(y>>%d)", n, 8-n), func(v byte) byte { return bits.RotateLeft8(v, n) })
			check(fmt.Sprintf("R=(1u<<%d)^R;response=R", n), func(v byte) byte { return v ^ (1 << n) })
		})
	}
	check("R^=1u<<(sample&7);response=R", func(v byte) byte { return v ^ (1 << (v & 7)) })
	check("response=1u<<(sample&15)", func(v byte) byte { return 1 << (v & 15) })
	check("response=R/2", func(v byte) byte { return v / 2 })
	check("b=1-b;response=R", func(v byte) byte { return v ^ 16 })
	check("b=~b;response=R", func(v byte) byte { return v | 16 })
	check("R=(R&~48)|((sample&3)<<4);response=R", func(v byte) byte { return v&^48 | (v&3)<<4 })
	check("response=((R^0x5a)&0x3c)|0x81", func(v byte) byte { return ((v ^ 0x5a) & 0x3c) | 0x81 })
	check("response=((R>>1)==3)", func(v byte) byte {
		if v>>1 == 3 {
			return 1
		}
		return 0
	})
	check("response=(R<<4)>>4", func(v byte) byte { return v })
}

func TestVolatileFieldReads(t *testing.T) {
	out, err := Compile([]byte(bitRegisters+"void main(){for(;;){R=(P<<4)|(P>>4);}}"), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.Listing, "MOVAD [144]") != 2 {
		t.Fatal(out.Listing)
	}
}
