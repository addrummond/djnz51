package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"strings"
	"testing"
)

func TestSharedArithmetic(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 volatile unsigned long x,y;
 unsigned char read_input(){return sample;}
 void main(){
 while(1){
 if(command==3){while(1){}}
 x=read_input();
 y=x*257UL;
 x=y*257UL;
 response=x>>8;
 }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := (*searchMemo)(nil).emitProgram(p, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The two sites call a common setup routine, which jumps to the
	// arithmetic loop with the caller's return address still on the stack.
	if strings.Count(out.Listing, "SJMP @arith.0") != 1 || out.Map.Stack != 2 {
		t.Fatal(out.Listing)
	}
	runStorage(t, src, out, []byte{0, 1, 127, 128, 255}, []byte{0, 2, 254, 0, 254})
}

func TestHelperDepth(t *testing.T) {
	p, err := ir.Parse([]byte(`
 void bottom(){__djnz51_nop();}
 void via(){bottom();}
 void side(){__djnz51_nop();}
 void main(){bottom();side();via();}
 `))
	if err != nil {
		t.Fatal(err)
	}
	m, frames, _, err := layout(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if frames["bottom"].helperRoom || !frames["side"].helperRoom || !frames["via"].helperRoom || m.Stack != 6 {
		t.Fatal(m.StackPath, frames)
	}
}
