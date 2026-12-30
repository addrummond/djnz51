package mcs51

import (
	"math/bits"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/place"
)

func TestMachineIntrinsics(t *testing.T) {
	for _, tc := range []struct {
		name, decl, body, instruction string
		want                          func(byte) byte
	}{
		{"parity", "", `
            unsigned int n=256+x;
            bool odd=djnz51_parity(n++);
            response=odd+(n!=257+x)*2;`, "MOV C", func(x byte) byte { return byte(bits.OnesCount8(x) & 1) }},
		{"interrupts", "[[djnz51::sfr(0xa8)]] volatile unsigned char IE;", `
            IE=x & 128;
            bool outer=djnz51_irq_save();
            bool inner=djnz51_irq_save();
            IE |= 2;
            djnz51_irq_restore(inner);
            unsigned char masked=IE;
            djnz51_irq_restore(outer);
            unsigned char restored=IE;
            djnz51_irq_restore(256);
            unsigned char enabled=IE;
            IE=0;
            response=restored+(masked!=2 || enabled!=130 || inner);`, "JBC", func(x byte) byte { return x&128 | 2 }},
		{"ram", "static volatile bool pending;", `
            pending=x&1;
            bool was=djnz51_test_and_clear(pending);
            bool again=djnz51_test_and_clear(pending);
            response=was+2*again+4*pending;`, "JBC", func(x byte) byte { return x & 1 }},
		{"sbit", "[[djnz51::sfr(0x98)]] volatile unsigned char S; [[djnz51::sbit(S,1)]] volatile bool flag;", `
            S=x;
            bool was=djnz51_test_and_clear(flag);
            response=S^was;`, "JBC", func(x byte) byte { return x&^2 ^ ((x >> 1) & 1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := atomicSource(t, "#include <djnz51.h>\n"+tc.decl+`
volatile unsigned char command, sample, response;
void main(void) {for(;;){ if(command==3)for(;;){} unsigned char x=sample;`+tc.body+"}}")
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.Listing, "INLINE "+tc.instruction) {
				t.Fatal(out.Listing)
			}
			if tc.name == "ram" && out.Map.Locations["pending"].Space != place.BIT {
				t.Fatal(out.Map.Locations)
			}
			in, want := make([]byte, 256), make([]byte, 256)
			for i := range in {
				in[i] = byte(i)
				want[i] = tc.want(byte(i))
			}
			runStorage(t, src, out, in, want)
		})
	}
}

func TestIntrinsicConstraints(t *testing.T) {
	for _, body := range []string{
		"djnz51_irq_save(1);", "djnz51_irq_restore();", "djnz51_parity(1.0);", "djnz51_parity(&b);",
		"djnz51_test_and_clear(!b);", "djnz51_test_and_clear(1);", "djnz51_test_and_clear(ro);",
		"volatile bool v; djnz51_test_and_clear(v);", "djnz51_test_and_clear(acc);",
		"volatile bool *p=&b; djnz51_test_and_clear(b); *p=true;",
	} {
		src := atomicSource(t, `#include <djnz51.h>
volatile bool b;
const volatile bool ro;
[[djnz51::sbit(0xe0,1)]] volatile bool acc;
void main(void){`+body+"}")
		if _, err := Compile([]byte(src), false); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}
