package mcs51

import "testing"

func TestRegisterForwarding(t *testing.T) {
	var a Asm
	a.Emit("MOVRD", 2, 0x90)
	a.Label("sample")
	a.Emit("MOVAR", 2)
	a.Emit("ANLI", 42)
	a.Emit("MOVRA", 2)
	a.Emit("MOVDR", 0x90, 2)
	a.Emit("RET")
	forwardRegisters(&a)
	img, labels, _, err := a.Build()
	if err != nil || labels["sample"] != 2 || len(img) != 7 {
		t.Fatal(err, img, labels)
	}
	for i, b := range []byte{0xe5, 0x90, 0x54, 42, 0xf5, 0x90, 0x22} {
		if img[uint32(i)] != b {
			t.Fatal(img)
		}
	}
}

func TestRegisterLiveness(t *testing.T) {
	for _, kind := range []string{"loop", "argument", "result", "incoming"} {
		t.Run(kind, func(t *testing.T) {
			var a Asm
			a.Label("start")
			a.Emit("MOVAR", 4)
			a.Emit("MOVRD", 4, 0x90)
			a.Label("read")
			a.Emit("MOVAR", 4)
			switch kind {
			case "loop":
				a.Jump("JNZ", "start")
			case "argument":
				a.Jump("LCALL", "start")
			case "result":
				a.Emit("RET")
			case "incoming":
				a.Jump("JZ", "read")
			}
			a.Emit("MOVRI", 4, 0)
			before := len(a.nodes)
			forwardRegisters(&a)
			if len(a.nodes) != before {
				t.Fatal(a.nodes)
			}
		})
	}
}

func TestForwardRegisterSetup(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup int
		want  int
	}{
		{"independent", 3, 3}, {"clobbers source", 7, 4}, {"clobbers copy", 2, 3}, {"live copy", 3, 5}, {"entry", 3, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var a Asm
			if tc.name == "entry" {
				a.Jump("JZ", "read")
			}
			a.Emit("MOVRD", 2, 7)
			a.Emit("MOVRI", tc.setup, 1)
			a.Label("read")
			a.Emit("MOVAR", 2)
			if tc.name == "live copy" {
				a.Emit("ADDR", 2)
			}
			a.Emit("RET")
			forwardRegisters(&a)
			if len(a.nodes) != tc.want+1 {
				t.Fatal(a.nodes)
			}
			if tc.name == "clobbers copy" && a.nodes[1].op != opMOVAI {
				t.Fatal(a.nodes)
			}
			if tc.name == "independent" && a.nodes[2].args[0] != 7 {
				t.Fatal(a.nodes)
			}
		})
	}
	var a Asm
	a.Emit("MOVRA", 2)
	a.Emit("MOVAI", 1)
	a.Emit("ADDR", 2)
	a.Emit("ADDCI", 0)
	a.Emit("RET")
	forwardRegisters(&a)
	peephole(&a)
	if len(a.nodes) != 3 || a.nodes[0].op != opADDI || a.nodes[0].args[0] != 1 {
		t.Fatal(a.nodes)
	}
}

func TestForwardAddSource(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		src                     int
		live, entry, zero, fold bool
	}{
		{"literal", 5, false, false, false, true},
		{"zero", 5, false, false, true, true},
		{"live copy", 5, true, false, false, false},
		{"branch target", 5, false, true, false, false},
		{"peripheral", 0x90, false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var a Asm
			if tc.entry {
				a.jump(opJZ, "add")
			}
			a.emit(opMOVRD, 2, tc.src)
			if tc.zero {
				a.emit(opCLR_A)
			} else {
				a.emit(opMOVAI, 176)
			}
			a.Label("add")
			a.emit(opADDR, 2)
			if tc.live {
				a.emit(opMOVAR, 2)
			}
			a.emit(opRET)
			before := len(a.nodes)
			forwardRegisters(&a)
			if tc.fold {
				if len(a.nodes) != before-1 || a.nodes[2].op != opADDR || a.nodes[2].args[0] != tc.src {
					t.Fatal(a.nodes)
				}
			} else if len(a.nodes) != before {
				t.Fatal(a.nodes)
			}
		})
	}
}
