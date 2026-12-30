package mcs51

import (
	"fmt"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
	"strings"
	"testing"
)

func TestCompactZeros(t *testing.T) {
	var a Asm
	a.Line(7)
	a.Emit("MOVDI", 0x26, 0)
	a.Emit("MOVDI", 0x25, 42)
	a.Label("next")
	a.Emit("MOVRI", 3, 0)
	a.Emit("MOV@R0I", 0)
	a.Emit("MOVDR", 0x27, 3)
	a.Emit("RET")
	reduceMoves(&a, &ir.Program{}, Map{Placement: place.Result{DirectEnd: 64}})
	img, labels, lst, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0xe4, 0xf5, 0x26, 0x75, 0x25, 42, 0xfb, 0xf6, 0x8b, 0x27, 0x22}
	if labels["next"] != 6 || len(img) != len(want) || !strings.Contains(lst, "L7  CLR A") {
		t.Fatal(lst)
	}
	for j, b := range want {
		if img[uint32(j)] != b {
			t.Fatal(lst)
		}
	}
}

func TestCompactZerosBarriers(t *testing.T) {
	for _, tc := range []string{"live", "parity", "acc", "target", "sfr", "single", "raw", "carry"} {
		t.Run(tc, func(t *testing.T) {
			var a Asm
			if tc == "target" {
				a.Jump("JC", "middle")
			}
			a.Emit("MOVDI", 0x21, 0)
			a.Label("middle")
			if tc == "sfr" {
				a.Emit("MOVDI", 0x90, 0)
			}
			if tc != "single" {
				a.Emit("MOVDI", 0x20, 0)
			}
			switch tc {
			case "live":
				a.Emit("MOVDA", 0x22)
			case "acc":
				a.Emit("MOVAD", 0xe0)
			case "parity":
				a.Emit("MOVAD", 0xd0)
			case "carry":
				a.Emit("ADDCR", 4)
			case "raw":
				a.Emit("CLR A")
				a.Emit("CJNE", 3, -5)
			}
			a.Emit("RET")
			before, _, _, err := a.Build()
			if err != nil {
				t.Fatal(err)
			}
			reduceMoves(&a, &ir.Program{}, Map{Placement: place.Result{DirectEnd: 64}})
			after, _, lst, err := a.Build()
			if err != nil || !equalImage(before, after) {
				t.Fatal(err, lst)
			}
		})
	}
}

func TestZeroStoresBeforeBranch(t *testing.T) {
	for _, tc := range []string{"dead", "taken", "fallthrough", "parity"} {
		t.Run(tc, func(t *testing.T) {
			var a Asm
			a.Emit("MOVDI", 0x21, 0)
			a.Emit("MOVDI", 0x22, 0)
			a.Emit("MOVRD", 2, 0x94) // Read a peripheral without touching A.
			a.Jump("JC", "other")
			if tc == "fallthrough" {
				a.Emit("MOVDA", 0x23)
			}
			a.Emit("RET")
			a.Label("other")
			switch tc {
			case "taken":
				a.Emit("MOVDA", 0x24)
			case "parity":
				a.Emit("MOVAD", 0xd0)
			}
			a.Emit("RET")
			reduceMoves(&a, &ir.Program{}, Map{Placement: place.Result{DirectEnd: 64}})
			_, _, lst, err := a.Build()
			if err != nil || strings.Contains(lst, "CLR A") != (tc == "dead") {
				t.Fatal(err, lst)
			}
		})
	}
}

func TestZeroStoresInLoop(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response, x, y, z;
	void main(void) {
		while (1) {
			if (command == 3) { while (1) {} }
			x = sample;
			y = sample;
			z = sample;
			x = 0;
			y = 0;
			z = 0;
			if (sample & 1) y = 7;
			response = x + y + z;
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"x", "y", "z"} {
		if strings.Contains(out.Listing, fmt.Sprintf("MOVDI [%d 0]", out.Map.Data[name])) || !strings.Contains(out.Listing, fmt.Sprintf("MOVDA [%d]", out.Map.Data[name])) {
			t.Fatal(out.Listing)
		}
	}
	runStorage(t, src, out, []byte{1, 2, 255, 254}, []byte{7, 0, 7, 0})
}

func TestMultipleClearGroups(t *testing.T) {
	for _, capacity := range []int{6, 12} {
		a := Asm{nodes: make([]node, 0, capacity)}
		for _, line := range []int{7, 11} {
			a.Line(line)
			a.Emit("MOVDI", 0x21, 0)
			a.Emit("MOVRI", 3, 0)
			a.Emit("MOVAI", 5)
		}
		compactZeros(&a, []bool{false, true, false, false, true, false})
		if len(a.nodes) != 8 {
			t.Fatal(a.nodes)
		}
		for i, n := range a.nodes {
			if n.op != []opcode{opCLR_A, opMOVDA, opMOVRA, opMOVAI}[i%4] || n.line != 7+4*(i/4) {
				t.Fatal(a.nodes)
			}
		}
	}
}
