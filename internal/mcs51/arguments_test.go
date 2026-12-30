package mcs51

import (
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// The first caller needs R7 during setup, the second needs R6, and
// the first byte parameter occupies R5. Both must agree on the word.
func TestArgumentRegistersAcrossCallers(t *testing.T) {
	var a Asm
	for _, busy := range []int{7, 6} {
		a.Emit("MOVDI", 70, 10+busy)
		a.Emit("MOVDI", 71, 20+busy)
		a.Emit("MOVRD", busy, 0x90)
		a.Emit("MOVDR", 8, busy)
		a.Emit("MOVRI", 5, 1)
		a.Jump("LCALL", "mix")
	}
	a.Emit("RET")
	a.Label("mix")
	a.Emit("MOVAD", 70)
	a.Emit("XRL", 71)
	a.Emit("XRLR", 5)
	a.Emit("MOVDA", 9)
	a.Emit("RET")
	p := &ir.Program{Funcs: []ir.Func{{Name: "mix", Ret: ir.Void, Params: []ir.Type{ir.Byte, ir.Uint}}}}
	m := Map{Placement: place.Result{DirectEnd: 64}, FrameBase: map[string]int{"mix": 70}}
	slots := map[string]frame{"mix": {params: []int{5, 70}}}
	reduceFrameMoves(&a, p, m, slots)
	regs := slots["mix"].incoming
	lo, hi := regs[70], regs[71]
	if lo < 2 || lo > 4 || hi < 2 || hi > 4 || lo == hi {
		t.Fatal(regs, a.nodes)
	}
	calls := 0
	for _, n := range a.nodes {
		if n.op == opLCALL {
			if n.callLive != 1<<lo|1<<hi {
				t.Fatal(n)
			}
			calls++
		}
		for _, addr := range n.args[:directArgs(n)] {
			if addr == 70 || addr == 71 {
				t.Fatal(n)
			}
		}
	}
	if calls != 2 {
		t.Fatal(a.nodes)
	}
}

func TestArgumentRegisterBarriers(t *testing.T) {
	for _, tc := range []string{"nested", "survives", "borrowed", "pressure"} {
		t.Run(tc, func(t *testing.T) {
			var a Asm
			a.Emit("MOVDI", 70, 1)
			a.Emit("MOVDI", 71, 2)
			a.Jump("LCALL", "f")
			if tc == "survives" {
				a.Emit("MOVDD", 8, 70)
				// A later call where the input dies cannot select a
				// register independently of this first call.
				a.Emit("MOVDI", 70, 3)
				a.Emit("MOVDI", 71, 4)
				a.Jump("LCALL", "f")
			}
			a.Emit("RET")
			a.Label("f")
			if tc == "nested" || tc == "borrowed" {
				a.Jump("LCALL", "g")
			}
			if tc == "pressure" {
				for r := 2; r <= 7; r++ {
					a.Emit("MOVRD", r, 0x90)
				}
			}
			if tc != "borrowed" {
				a.Emit("MOVDD", 9, 70)
			}
			a.Emit("RET")
			a.Label("g")
			var code []ir.Inst
			if tc == "borrowed" {
				a.Emit("MOVDD", 10, 70)
				code = []ir.Inst{{Op: ir.OpLoad, Name: "outer", Dst: 0}}
			}
			a.Emit("RET")
			p := &ir.Program{Funcs: []ir.Func{{Name: "f", Ret: ir.Void, Params: []ir.Type{ir.Uint}}, {Name: "g", Ret: ir.Void, Temps: []ir.Type{ir.Byte}, Code: code}}}
			m := Map{Placement: place.Result{DirectEnd: 64}, FrameBase: map[string]int{"f": 70, "g": 80}, Data: map[string]int{"outer": 70}}
			slots := map[string]frame{"f": {params: []int{70}}, "g": {}}
			reduceFrameMoves(&a, p, m, slots)
			if _, ok := slots["f"].incoming[70]; ok {
				t.Fatal(tc, a.nodes)
			}
		})
	}
}

// Exercise a wide argument next to a fixed byte argument. Both callers
// use the same function, and the second consumes the first word result.
func TestLiveRegisterArguments(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 unsigned int mix(unsigned char tag, unsigned int x) {
    if (tag & 1) return x ^ (x >> 3);
    return x + tag;
 }
 unsigned int first(unsigned char s) { return mix(s, s * 257u); }
 unsigned int second(unsigned char s, unsigned int x) {
    return mix(s ^ 13, x + 0x55aau);
 }
 void main(void) {
    while(1) {
        unsigned char s;
        unsigned int y;
        if(command == 3){while(1){}}
        s = sample;
        y = second(s,first(s));
        response = y ^ (y >> 8);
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
	mix := func(tag byte, x uint16) uint16 {
		if tag&1 != 0 {
			return x ^ (x >> 3)
		}
		return x + uint16(tag)
	}
	var in, want []byte
	for i := range 256 {
		s := byte(i)
		y := mix(s^13, mix(s, uint16(s)*257)+0x55aa)
		in = append(in, s)
		want = append(want, byte(y^(y>>8)))
	}
	runStorage(t, src, out, in, want)
}
