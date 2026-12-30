package mcs51

import (
	"fmt"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func TestPressurePlacement(t *testing.T) {
	for _, size := range []int{87, 93, 98, 140} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			src := fmt.Sprintf(`
 volatile unsigned char command; volatile unsigned char response; volatile unsigned char sample;
 unsigned long inc(unsigned long x){return x+1;}
 unsigned long combine(unsigned long x){return x + inc(x) + inc(x+2) + x/257UL;}
 void main(){unsigned char buf[%d];while(true){
 if(command==3){while(true){}}
 buf[0]=sample;
 buf[%d]=combine(sample);
 response=buf[0]+buf[%d];
 }}`, size, size-1, size-1)
			// Keep the temporary demand fixed across optimization passes.
			p, err := ir.Parse([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			out, err := (*searchMemo)(nil).emitProgram(p, false, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			m := out.Map
			if size == 87 && m.CallFloor == nil || size == 93 && m.StackBase < 128 || size == 98 && m.Locations["@main.0.buf"].Space != place.IDATA || size == 140 && m.Locations["@main.0.buf"].Space != place.XDATA {
				t.Fatal(m)
			}
			if !stackFits(m) {
				t.Fatal(m)
			}
			runStorage(t, src, out, []byte{0, 1, 5, 255}, []byte{4, 8, 24, 0})
		})
	}
}
