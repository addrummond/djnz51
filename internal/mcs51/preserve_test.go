package mcs51

import (
	"math/bits"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func TestRegistersAcrossNestedCalls(t *testing.T) {
	for _, tc := range []string{"shared", "full", "borrowed", "unknown"} {
		t.Run(tc, func(t *testing.T) {
			var a Asm
			caller := func(name, child string, x int) {
				a.Label(name)
				a.Emit("MOVDI", x, 42)
				a.Jump("LCALL", child)
				a.Emit("MOVAD", x)
				a.Emit("MOVDA", x-60)
				a.Emit("RET")
				a.Label("@end." + name)
			}
			caller("outer", "inner", 70)
			caller("inner", "leaf", 80)
			a.Label("leaf")
			a.Emit("MOVRD", 7, 0x90)
			if tc == "full" {
				for r := 2; r < 7; r++ {
					a.Emit("MOVRD", r, 0x90)
				}
			}
			a.Emit("RET")
			if tc != "unknown" {
				a.Label("@end.leaf")
			}
			p := &ir.Program{Funcs: []ir.Func{{Name: "outer", Ret: ir.Void}, {Name: "inner", Ret: ir.Void}, {Name: "leaf", Ret: ir.Void}}}
			m := Map{Placement: place.Result{DirectEnd: 64}, FrameBase: map[string]int{"outer": 70, "inner": 80, "leaf": 90}}
			if tc == "borrowed" {
				m.Data = map[string]int{"saved": 70}
				p.Funcs[1].Code = []ir.Inst{{Op: ir.OpLoad, Name: "saved", Dst: 0}}
				p.Funcs[1].Temps = []ir.Type{ir.Byte}
			}
			reduceFrameMoves(&a, p, m, map[string]frame{"outer": {}, "inner": {}, "leaf": {}})
			var masks []byte
			for _, n := range a.nodes {
				if n.op == opLCALL {
					masks = append(masks, n.callLive)
				}
			}
			if len(masks) != 2 {
				t.Fatal(a.nodes)
			}
			outer, inner := masks[0], masks[1]
			if tc == "full" || tc == "unknown" {
				if outer|inner != 0 {
					t.Fatal(masks)
				}
				return
			}
			if bits.OnesCount8(inner) != 1 || inner&0x83 != 0 {
				t.Fatal(masks)
			}
			if tc == "borrowed" {
				if outer != 0 {
					t.Fatal(masks)
				}
			} else if bits.OnesCount8(outer) != 1 || outer&(inner|0x83) != 0 {
				t.Fatal(masks)
			}
		})
	}
}

func TestLivePreservedCallerByte(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response,tick;
 void bump(void){tick+=1;}
 void twice(void){bump();bump();}
 void main(void){
    while(1){
      unsigned char x;
      if(command==3){while(1){}}
      tick=sample;
      x=sample^0x55;
      twice();
      response=x+tick;
    }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := emitSearch(p, false, nil, nil, true, nil, 2*outlinePasses)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Listing, "CALL twice") || !strings.Contains(out.Listing, "MOVRA [") || !strings.Contains(out.Listing, "MOVAR [") {
		t.Fatal(out.Listing)
	}
	var in, want []byte
	for i := range 256 {
		in = append(in, byte(i))
		want = append(want, byte((i^0x55)+i+2))
	}
	runStorage(t, src, out, in, want)
}
