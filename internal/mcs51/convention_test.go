package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"strings"
	"testing"
)

func TestAccumulatorCalls(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response, tmp;
 unsigned char step(unsigned char x) {
    if(x & 1) return x ^ 55;
    return x + 9;
 }
 void main(void){
    while(1){
        if(command==3){while(1){}}
        tmp = step(sample ^ 93) ^ 42;
        response = step(tmp ^ 137) ^ 65;
    }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := (&searchMemo{listing: true}).emitCandidate(p, false, nil, nil, true, nil, 2*outlinePasses, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.Listing, "CALL step") != 2 || strings.Count(out.Listing, "MOVRA [5]") != 1 || strings.Contains(out.Listing, "MOVAR [6]") {
		t.Fatal(out.Listing)
	}
	if c := out.Conventions["step"]; len(c.Arguments) != 1 || c.Arguments[0] != "x → A" || c.Result != "A" {
		t.Fatal(c)
	}
	var in, want []byte
	step := func(x byte) byte {
		if x&1 != 0 {
			return x ^ 55
		}
		return x + 9
	}
	for i := range 256 {
		in = append(in, byte(i))
		want = append(want, step(step(byte(i)^93)^42^137)^65)
	}
	runStorage(t, src, out, in, want)
}

func TestFrameArgumentConvention(t *testing.T) {
	p := &ir.Program{Funcs: []ir.Func{{Name: "f", Params: []ir.Type{ir.Uint}, Ret: ir.Void}}}
	slots := map[string]frame{"f": {params: []int{90}}}
	for _, tc := range []string{"zero", "borrowed", "branch"} {
		t.Run(tc, func(t *testing.T) {
			var a Asm
			for i := range 3 {
				a.Emit("MOVDI", 90, i)
				if tc == "branch" && i == 2 {
					a.Jump("JC", "enter")
				}
				a.Emit("MOVDI", 91, 0)
				if tc == "branch" && i == 2 {
					a.Label("enter")
				}
				a.Jump("LCALL", "f")
			}
			a.Emit("RET")
			a.Label("f")
			a.Emit("MOVAD", 91)
			a.Emit("RET")
			a.Label("@end.f")
			var borrowed borrowedParams
			if tc == "borrowed" {
				borrowed = borrowedParams{"f": {true}}
			}
			alt := a.accumulatorCalls(p, slots, borrowed)
			if tc != "zero" {
				if alt != nil {
					t.Fatal("unexpected convention")
				}
				return
			}
			if alt == nil {
				t.Fatal("expected frame byte in A")
			}
			_, _, lst, err := alt.Build()
			if err != nil || strings.Count(lst, "CLR A") != 3 || strings.Count(lst, "MOVDA [91]") != 1 {
				t.Fatal(err, lst)
			}
		})
	}
}

func TestSplitArgument(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 unsigned char mix(unsigned int x) {
    return (x >> 8) ^ x;
 }
 void main(void){
    while(1){
        if(command==3){while(1){}}
        response = mix(sample) ^ mix(512u) ^ mix(1024u);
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
	if !strings.Contains(out.Listing, "MOVAI [2]") || !strings.Contains(out.Listing, "MOVAI [4]") || strings.Count(out.Listing, "CALL mix") != 3 {
		t.Fatal(out.Listing)
	}
	var in, want []byte
	for i := range 256 {
		in = append(in, byte(i))
		want = append(want, byte(i)^6)
	}
	runStorage(t, src, out, in, want)
	// The original and specialized schedules can finish in either
	// order. Check both source mappings and the linked result.
	recordInline(out, p, nil)
	serial := new(searchMemo).trySchedule(out, false)
	if !strings.Contains(serial.Listing, "mix.const") {
		t.Fatal("expected a specialized call in the winning schedule")
	}
	for _, workers := range []int{2, 4} {
		m := &searchMemo{slots: make(chan struct{}, workers-1)}
		got := m.trySchedule(out, false)
		compareArtifacts(t, got, serial)
		runStorage(t, src, got, in, want)
	}
}

// One caller consumes the result in A, another also needs the original
// register. Both return paths must deliver the chosen byte in A.
func TestAccumulatorResultWithLiveRegister(t *testing.T) {
	p := &ir.Program{Funcs: []ir.Func{{Name: "f", Ret: ir.Uint}}}
	var a Asm
	a.Jump("LCALL", "f")
	a.Emit("MOVAR", 7)
	a.Emit("MOVDA", 22)
	a.Jump("LCALL", "f")
	a.Emit("MOVAR", 7)
	a.Emit("MOVDR", 23, 7)
	a.Emit("RET")
	a.Label("f")
	a.Jump("JC", "other")
	a.Emit("MOVRI", 6, 1)
	a.Emit("MOVRA", 7)
	a.Emit("RET")
	a.Label("other")
	a.Emit("MOVRI", 6, 2)
	a.Emit("MOVRI", 7, 0)
	a.Emit("RET")
	a.Label("@end.f")
	alt := a.accumulatorCalls(p, nil, nil)
	if alt == nil {
		t.Fatal("expected high byte in A")
	}
	_, _, lst, err := alt.Build()
	if err != nil || strings.Count(lst, "MOVRA [7]") != 1 || strings.Contains(lst, "MOVAR [7]") || !strings.Contains(lst, "CLR A") {
		t.Fatal(err, lst)
	}
}
