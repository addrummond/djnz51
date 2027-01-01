package mcs51

import (
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

func TestPrivateCopies(t *testing.T) {
	var a Asm
	a.Emit("MOVRI", 2, 42)
	a.Emit("MOVDR", 75, 2)
	a.Emit("MOVAD", 75)
	a.Emit("XRLI", 0)
	a.Emit("MOVDA", 12)
	a.Emit("MOVDA", 12)
	a.Emit("RET")
	reduceMoves(&a, &ir.Program{}, Map{Placement: place.Result{DirectEnd: 64}})
	img, _, lst, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x7a, 42, 0xea, 0xf5, 12, 0xf5, 12, 0x22}
	if len(img) != len(want) {
		t.Fatal(lst)
	}
	for j, b := range want {
		if img[uint32(j)] != b {
			t.Fatal(lst)
		}
	}
}

func TestMoveBarriers(t *testing.T) {
	p := &ir.Program{Funcs: []ir.Func{{
		Locals:  []ir.Global{{Name: "v", Type: ir.Uint, Volatile: true}, {Name: "escaped", Type: ir.Byte}, {Name: "array", Type: ir.Byte}},
		Objects: []ir.Object{{Name: "array", Members: []string{"array"}, Size: 3, Array: true}},
		Code:    []ir.Inst{{Op: ir.OpAddr, Name: "escaped"}},
	}}}
	m := Map{Placement: place.Result{DirectEnd: 64}, Data: map[string]int{"v": 64, "escaped": 66, "array": 67}, FrameBase: map[string]int{"f": 80}}
	var a Asm
	for _, d := range []int{12, 65, 66, 69, 80, 0x90, 0xe0} {
		a.Emit("MOVDI", d, 1)
	}
	a.Emit("MOVRD", 2, 0xe0)
	a.Emit("MOVRD", 2, 0x90)
	a.Emit("MOVRI", 4, 7)
	a.Jump("LCALL", "f")
	a.Emit("MOVRI", 4, 7)
	a.Emit("RET")
	before := len(a.nodes)
	reduceMoves(&a, p, m)
	if len(a.nodes) != before {
		t.Fatal(a.nodes)
	}
}

func TestMoveLoop(t *testing.T) {
	var a Asm
	a.Emit("MOVRI", 2, 3)
	a.Label("loop")
	a.Emit("MOVAR", 2)
	a.Emit("MOVRA", 6)
	a.Emit("MOVRI", 2, 4)
	a.Jump("JNZ", "loop")
	a.Emit("RET")
	before := len(a.nodes)
	reduceMoves(&a, &ir.Program{}, Map{Placement: place.Result{DirectEnd: 64}})
	if len(a.nodes) != before {
		t.Fatal(a.nodes)
	}
}

func TestReturnRegisters(t *testing.T) {
	for _, tc := range []struct {
		typ  ir.Type
		mask byte
	}{{ir.Void, 0}, {ir.Byte, 0x40}, {ir.Uint, 0xc0}, {ir.Ulong, 0xf0}} {
		var a Asm
		a.Label("f")
		for r := 4; r < 8; r++ {
			a.Emit("MOVRI", r, r+10)
		}
		a.Emit("RET")
		a.Label("@end.f")
		reduceMoves(&a, &ir.Program{Funcs: []ir.Func{{Name: "f", Ret: tc.typ}}}, Map{})
		var got byte
		for _, n := range a.nodes {
			if n.op == opMOVRI {
				got |= 1 << n.args[0]
			}
		}
		if got != tc.mask {
			t.Errorf("return type %v keeps %08b, want %08b", tc.typ, got, tc.mask)
		}
	}
}

func TestRegisterFactsFollowPlacement(t *testing.T) {
	f := ir.Func{Name: "f", Temps: []ir.Type{ir.Uint},
		Locals: []ir.Global{{Name: "v", Type: ir.Uint, Volatile: true}, {Name: "ptr", Type: ir.Byte}},
		Code:   []ir.Inst{{Op: ir.OpLoad, Name: "arg", Dst: 0}, {Op: ir.OpAddr, Name: "ptr"}},
	}
	p := &ir.Program{Funcs: []ir.Func{f}}
	facts := []*functionFacts{summarize(f)}
	m := Map{Placement: place.Result{DirectEnd: 64}, FrameBase: map[string]int{"f": 80}}
	for _, base := range []int{64, 80} {
		m.Data = map[string]int{"arg": base, "v": base + 2, "ptr": base + 4}
		inputs := map[string]byteSet{}
		safe := registerInputs(p, m, facts, nil, inputs)
		var want byteSet
		if base == 64 {
			want.include(64)
			want.include(65)
		}
		if inputs["f"] != want {
			t.Fatalf("base %d: borrowed %v, want %v", base, inputs["f"], want)
		}
		for i := 64; i < 96; i++ {
			if safe.has(i) != (i < base+2 || i > base+4) {
				t.Fatalf("base %d: wrong eligibility at %d", base, i)
			}
		}
	}
}

func TestBitBranchKeepsBothDefinitions(t *testing.T) {
	for _, op := range []opcode{opJB, opJNB} {
		var a Asm
		a.Label("f")
		a.emit(opMOVRI, 6, 42)
		a.jump(op, "join", 0xe3)
		a.emit(opMOVRI, 6, 0)
		a.Label("join")
		a.emit(opRET)
		a.Label("@end.f")
		reduceMoves(&a, &ir.Program{Funcs: []ir.Func{{Name: "f", Ret: ir.Byte}}}, Map{})
		count := 0
		for _, n := range a.nodes {
			if n.op == opMOVRI {
				count++
			}
		}
		if count != 2 {
			t.Fatalf("lost a return value across bit branch: %v", a.nodes)
		}
	}
}
