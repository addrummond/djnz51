package mcs51

import (
	"slices"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestCallLocations(t *testing.T) {
	p := &ir.Program{Funcs: []ir.Func{{Name: "f", Params: []ir.Type{ir.Ulong, ir.Byte, ir.Byte, ir.Uint}, Ret: ir.Uint, Arguments: []ir.Argument{
		{Name: "v", Slot: 0}, {Name: "dps", Slot: 1}, {Name: "mode", Slot: -1, Constant: true, Value: 3},
		{Name: "str", Slot: 2, Base: "@u23.inner_main.11.sbuf"}, {Name: "state", Slot: -1, Base: "&adcbuf"}, {Name: "n", Slot: 3},
	}}}}
	slots := map[string]frame{"f": {params: []int{120, 4, 3, 85}, incoming: map[int]int{120: 7}}}
	got := describeCalls(p, slots, borrowedParams{"f": {3: true}}, map[string]accumulatorABI{"f": {input: 3, output: 2}})["f"]
	want := []string{"v → R7, 0x79–0x7B", "dps → R4", "mode = 0x3", "str → inner_main::sbuf + A", "state → &adcbuf", "n → caller frame"}
	if !got.Specialized || !slices.Equal(got.Arguments, want) || got.Result != "R6, A" {
		t.Fatal(got)
	}
}
