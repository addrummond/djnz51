package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
)

func TestShortenAdds(t *testing.T) {
	for _, tc := range []struct {
		value      int
		next, want string
	}{
		{0, "RRC", "CLR"},
		{1, "RET", "INCA"},
		{255, "RET", "DECA"},
		{1, "RLC", "ADDI"},
		{255, "RRC", "ADDI"},
		{1, "ADDCI", "ADDI"},
		{1, "JC", "ADDI"},
		{2, "RET", "ADDI"},
	} {
		var a Asm
		a.Emit("ADDI", tc.value)
		a.Emit("MOVRA", 3)
		a.Emit(tc.next, 0)
		peephole(&a)
		if got := a.nodes[0].op.String(); got != tc.want {
			t.Errorf("add %d before %s became %s, want %s", tc.value, tc.next, got, tc.want)
		}
	}
}

func TestPeepholeBarriers(t *testing.T) {
	for _, op := range []string{"MOVAD", "MOVCBIT", "CJNE"} {
		var a Asm
		a.Emit("ADDI", 0)
		a.Emit(op, 0xd0, 0)
		peephole(&a)
		if a.nodes[0].op != opADDI {
			t.Fatal(op)
		}
	}
	var a Asm
	a.Jump("JZ", "join")
	a.Emit("CLR A")
	a.Label("join")
	a.Emit("ADDCI", 0)
	peephole(&a)
	if a.nodes[3].op != opADDCI {
		t.Fatal(a.nodes)
	}
}

func TestCombinedImmediates(t *testing.T) {
	a := Asm{multi: true}
	a.Emit("CLR A")
	a.Emit("ADDCI", 0)
	a.Line(10)
	a.Emit("ORLI", 128)
	a.Line(11)
	a.Emit("ORLI", 64)
	a.Emit("ORLI", 4)
	a.Emit("ANLI", 127)
	a.Emit("ANLI", 63)
	a.Emit("XRLI", 15)
	a.Emit("XRLI", 7)
	a.Emit("ADDI", 255)
	a.Emit("RET")
	peephole(&a)
	img, _, _, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	if len(a.nodes) != 7 || a.nodes[2].also == nil {
		t.Fatal(a.nodes)
	}
	for i, b := range []byte{0xe4, 0x33, 0x44, 196, 0x54, 63, 0x64, 8, 0x14, 0x22} {
		if img[uint32(i)] != b {
			t.Fatalf("byte %d: got %x, want %x", i, img[uint32(i)], b)
		}
	}
}

func TestReuseDivision(t *testing.T) {
	for _, tc := range []struct {
		name               string
		src, save, divisor int
		branch             bool
		want               int
	}{
		{"quotient and remainder", 5, 6, 8, false, 1},
		{"overwritten dividend", 5, 5, 8, false, 2},
		{"different dividend", 4, 6, 8, false, 2},
		{"different divisor", 5, 6, 7, false, 2},
		{"branch target", 5, 6, 8, true, 2},
	} {
		var a Asm
		if tc.branch {
			a.Jump("JZ", "second")
		}
		a.Emit("MOVAR", 5)
		a.Emit("MOVDI", 0xf0, 8)
		a.Emit("DIVAB")
		a.Emit("MOVRA", tc.save)
		a.Label("second")
		a.Emit("MOVAR", tc.src)
		a.Emit("MOVDI", 0xf0, tc.divisor)
		a.Emit("DIVAB")
		a.Emit("MOVRD", 7, 0xf0)
		peephole(&a)
		count := 0
		for _, n := range a.nodes {
			if n.op == opDIVAB {
				count++
			}
		}
		if count != tc.want {
			t.Errorf("%s: %d divisions", tc.name, count)
		}
	}
}

func TestReuseDPTR(t *testing.T) {
	var a Asm
	a.Emit("MOVDPTR", 255)
	a.Emit("MOVXA@DPTR")
	a.Label("source")
	a.Emit("MOVDPTR", 256)
	a.Emit("MOVX@DPTRA")
	a.Emit("MOVDPTR", 256)
	a.Label("entry")
	a.Emit("MOVDPTR", 257)
	a.Emit("MOVDI", 0x82, 0)
	a.Emit("MOVDPTR", 258)
	a.Jump("LCALL", "fn")
	a.Emit("MOVDPTR", 259)
	a.Jump("JMP", "entry")
	reuseDPTR(&a, a.registerTargets())
	if len(a.nodes) != 12 || a.nodes[3].op != opINCDPTR || a.nodes[6].op != opMOVDPTR || a.nodes[8].op != opMOVDPTR || a.nodes[10].op != opMOVDPTR {
		t.Fatal(a.nodes)
	}
}

func TestDoubleCopy(t *testing.T) {
	for r := range 8 {
		for _, copyOp := range []opcode{opMOVAR, opMOVRA} {
			for _, shift := range []opcode{opRLC, opADD} {
				var a Asm
				a.emit(copyOp, r)
				if shift == opRLC {
					a.emit(opCLR)
					a.sourceLabel("line")
					a.emit(opRLC)
				} else {
					a.emit(opADD, acc)
				}
				peephole(&a)
				img, _, lst, err := a.Build()
				if err != nil || len(img) != 2 || img[1] != byte(0x28+r) || !strings.Contains(lst, DoubleANote) {
					t.Fatal(err, lst)
				}
				var cpu emu.CPU
				cpu.Code[0], cpu.Code[1] = img[0], img[1]
				for i := range 512 {
					cpu.PC = 0
					cpu.SetDirect(0xd0, byte(i>>1)&128)
					cpu.SetDirect(acc, byte(i))
					cpu.IRAM[r] = byte(i)
					if copyOp == opMOVRA {
						cpu.IRAM[r] ^= 255
					} else {
						cpu.SetDirect(acc, ^byte(i))
					}
					for range 2 {
						if err := cpu.Step(); err != nil {
							t.Fatal(err)
						}
					}
					if cpu.Direct(acc) != byte(i*2) || cpu.Direct(0xd0)&128 != byte(i)&128 || cpu.IRAM[r] != byte(i) {
						t.Fatalf("input %d\n%s", i, lst)
					}
				}
			}
		}
	}
}

func TestShiftBarriers(t *testing.T) {
	for _, op := range []opcode{opJC, opJNC} {
		var a Asm
		a.jump(op, "join")
		a.emit(opMOVAR, 3)
		a.Label("join")
		a.emit(opCLR)
		a.emit(opRLC)
		a.emit(opSUBB, acc)
		a.emit(opANLI, 16)
		a.jump(op, "join")
		peephole(&a)
		if len(a.nodes) != 8 || a.nodes[4].op != opRLC || a.nodes[6].op != opANLI {
			t.Fatal(a.nodes)
		}
	}
}

func TestMaskCopyLiveCarry(t *testing.T) {
	var a Asm
	a.emit(opMOVAR, 3)
	a.emit(opSUBB, acc)
	a.emit(opANLI, 16)
	a.emit(opRLC)
	peephole(&a)
	img, _, lst, err := a.Build()
	if err != nil || len(img) != 5 || img[1] != 0x9b || !strings.Contains(lst, CarryMaskNote) {
		t.Fatal(err, lst)
	}
	var cpu emu.CPU
	for i, b := range img {
		cpu.Code[i] = b
	}
	for i := range 512 {
		cpu.PC = 0
		cpu.SetDirect(0xd0, byte(i>>1)&128)
		cpu.IRAM[3] = byte(i)
		for range 4 {
			if err := cpu.Step(); err != nil {
				t.Fatal(err)
			}
		}
		if cpu.Direct(acc) != byte(i>>8)*33 {
			t.Fatalf("input %d\n%s", i, lst)
		}
	}
}

func TestClearedCarry(t *testing.T) {
	for _, tc := range []struct {
		op, want opcode
		arg      int
	}{
		{opADDCI, opADDI, 21}, {opADDC, opADD, 0x41}, {opADDCR, opADDR, 5}, {opRLC, opADDR, 3},
	} {
		for _, entry := range []bool{false, true} {
			var a Asm
			if entry {
				a.jump(opJZ, "join")
			}
			a.emit(opCLR)
			a.Label("join")
			a.emit(opMOVAR, 3)
			if tc.op == opRLC {
				a.emit(tc.op)
			} else {
				a.emit(tc.op, tc.arg)
			}
			peephole(&a)
			last := a.nodes[len(a.nodes)-1]
			if entry {
				if len(a.nodes) != 5 || last.op != tc.op {
					t.Fatal(tc, a.nodes)
				}
			} else if len(a.nodes) != 3 || last.op != tc.want || last.args[0] != tc.arg {
				t.Fatal(tc, a.nodes)
			}
		}
	}
}

func TestRegisterAddZero(t *testing.T) {
	for _, used := range []bool{false, true} {
		var a Asm
		a.emit(opMOVRA, 2)
		a.emit(opCLR_A)
		a.emit(opADDR, 2)
		if used {
			a.emit(opADDCR, 2)
		}
		a.emit(opRET)
		forwardRegisters(&a)
		peephole(&a)
		if used && len(a.nodes) != 5 || !used && (len(a.nodes) != 1 || a.nodes[0].op != opRET) {
			t.Fatal(a.nodes)
		}
	}
}

func TestZeroAddBeforeSavedShift(t *testing.T) {
	var a Asm
	a.emit(opADDI, 0)
	a.emit(opMOVRA, 3)
	a.emit(opRLC)
	peephole(&a)
	img, _, lst, err := a.Build()
	if err != nil || len(img) != 2 || img[0] != 0xfb || img[1] != 0x2b {
		t.Fatal(err, lst)
	}
}

func TestZeroAddBranchCarry(t *testing.T) {
	for _, live := range []bool{true, false} {
		var a Asm
		a.emit(opADDI, 0)
		a.jump(opJZ, "join")
		a.emit(opADDI, 5)
		a.Label("join")
		if live {
			a.emit(opRRC)
		}
		a.emit(opRET)
		peephole(&a)
		if live && a.nodes[0].op != opCLR || !live && a.nodes[0].op != opJZ {
			t.Fatal(a.nodes)
		}
	}
}

func TestZeroAddBetweenRewrites(t *testing.T) {
	var a Asm
	a.emit(opSUBB, acc)
	a.emit(opADDI, 0)
	a.emit(opANLI, 16)
	a.emit(opRET)
	peephole(&a)
	if len(a.nodes) != 3 || a.nodes[0].op != opSUBB || a.nodes[1].op != opANLI {
		t.Fatal(a.nodes)
	}
}

// Compaction must preserve edits both before the first gap and after
// it. The marker belongs between the two surviving instructions.
func TestCompactAcrossMarker(t *testing.T) {
	a := Asm{multi: true, extended: true}
	a.Line(10)
	a.Emit("ORLI", 4)
	a.Label("f.2")
	a.Line(20)
	a.Emit("ORLI", 2)
	a.Line(30)
	a.Emit("CLR A")
	a.Line(40)
	a.Emit("ADDCI", 0)
	a.Line(50)
	a.Emit("MOVDPTR", 0x1234)
	a.Line(60)
	a.Emit("MOVDPTR", 0x1234)
	a.Line(70)
	a.Emit("MOVDPTR", 0x1235)
	peephole(&a)
	img, labels, _, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x44, 6, 0xe4, 0x33, 0x90, 0x12, 0x34, 0xa3}
	if labels["f.2"] != 2 || len(img) != len(want) || len(a.nodes) != 6 {
		t.Fatal(labels, img, a.nodes)
	}
	for i, b := range want {
		if img[uint32(i)] != b {
			t.Fatalf("byte %d = %x, want %x", i, img[uint32(i)], b)
		}
	}
	for i, line := range map[int]int{0: 20, 4: 60} {
		n := a.nodes[i]
		if n.line != line-10 || n.also == nil || n.also.line != line || n.also.next != nil {
			t.Fatalf("lost source at %d: %+v", i, n)
		}
	}
	if a.nodes[3].line != 40 || a.nodes[5].line != 70 {
		t.Fatal(a.nodes)
	}
}

// Run the converged sweep on a stable stream of register/ALU operations.
func BenchmarkRegisterSweep(b *testing.B) {
	var a Asm
	for range 1024 {
		a.emit(opMOVAR, 3)
		a.emit(opADDI, 9)
		a.emit(opMOVRA, 4)
	}
	a.refs = bindRegisterLabels(a.nodes)
	b.ReportAllocs()
	for b.Loop() {
		forwardRegisters(&a)
		peephole(&a)
	}
	if len(a.nodes) != 3072 {
		b.Fatal(len(a.nodes))
	}
}

func TestSubtractZero(t *testing.T) {
	for _, tc := range []struct {
		clear bool
		next  string
		first opcode
	}{
		{true, "RLC", opCLR}, {true, "CLR", opCLR}, {false, "RLC", opSUBBI},
	} {
		var a Asm
		if tc.clear {
			a.Emit("CLR")
		}
		a.Emit("SUBBI", 0)
		a.Emit(tc.next)
		peephole(&a)
		want := 2
		if tc.clear && tc.next == "CLR" {
			want = 1
		}
		if a.nodes[0].op != tc.first || len(a.nodes) != want {
			t.Fatal(a.nodes)
		}
	}
}
