package mcs51

import "testing"

func TestForwardValueJoin(t *testing.T) {
	for _, other := range []int{12, 13} {
		var a Asm
		a.Jump("JC", "other")
		a.Emit("MOVRI", 5, 12)
		a.Jump("JMP", "join")
		a.Label("other")
		a.Emit("MOVRI", 5, other)
		a.Label("join")
		a.Emit("MOVDI", 17, 12)
		reuseCopies(&a, byteSet{255})
		n := a.nodes[len(a.nodes)-1]
		if (n.op == opMOVDR) != (other == 12) {
			t.Fatal(other, a.nodes)
		}
	}
}

func TestZeroBranchEdges(t *testing.T) {
	var a Asm
	a.Jump("JZ", "zero")
	a.Emit("MOVDI", 17, 0)
	a.Jump("JNZ", "exit")
	a.Emit("MOVDI", 18, 0)
	a.Jump("JMP", "exit")
	a.Label("zero")
	a.Emit("MOVDI", 19, 0)
	a.Label("exit")
	a.Emit("MOVDI", 20, 0)
	var safe byteSet
	safe.include(acc)
	reuseCopies(&a, safe)
	for i, op := range map[int]string{1: "MOVDI", 3: "MOVDA", 6: "MOVDA", 8: "MOVDI"} {
		if a.nodes[i].op.String() != op {
			t.Fatal(a.nodes)
		}
	}
}

func TestValueEntryBarriers(t *testing.T) {
	for _, op := range []string{"JNZ", "LCALL"} {
		var a Asm
		a.Emit("MOVRI", 5, 23)
		a.Label("target")
		a.Emit("MOVDI", 17, 23)
		a.Emit("MOVRI", 5, 45)
		a.Jump(op, "target")
		reuseCopies(&a, byteSet{255})
		if a.nodes[2].op != opMOVDI {
			t.Fatal(op, a.nodes)
		}
	}
}

func TestForwardDPTR(t *testing.T) {
	for _, tc := range []struct {
		op   string
		want opcode
	}{
		{"same", opINCDPTR}, {"different", opMOVDPTR}, {"return", opINCDPTR}, {"backedge", opMOVDPTR}, {"call", opMOVDPTR}, {"symbol", opMOVDPTR}, {"write", opMOVDPTR},
	} {
		t.Run(tc.op, func(t *testing.T) {
			a := Asm{extended: true}
			a.Emit("MOVDPTR", 255)
			a.Jump("JC", "next")
			switch tc.op {
			case "different":
				a.Emit("MOVDPTR", 256)
			case "return":
				a.Jump("LCALL", "fail")
				a.Emit("RET")
				a.nodes[len(a.nodes)-1].localCode = true
			case "call":
				a.Jump("LCALL", "fn")
			case "symbol":
				a.Jump("MOVDPTR", "array")
			case "write":
				a.Emit("MOVDI", 0x83, 2)
			}
			a.Label("next")
			pos := len(a.nodes)
			a.Emit("MOVDPTR", 256)
			if tc.op == "backedge" {
				a.Jump("JNZ", "next")
			}
			reuseCopies(&a, byteSet{255})
			if a.nodes[pos].op != tc.want {
				t.Fatal(a.nodes)
			}
		})
	}
}

func TestPartialByteRotates(t *testing.T) {
	for _, barrier := range []bool{false, true} {
		var a Asm
		a.Emit("MOVRI", 2, 0)
		a.Emit("MOVRI", 3, 0)
		for range 9 {
			a.Emit("MOVAR", 2)
			a.Emit("RLC")
			a.Emit("MOVRA", 2)
			if barrier {
				a.Emit("CPLC")
			}
			a.Emit("MOVAR", 3)
			a.Emit("RLC")
			a.Emit("MOVRA", 3)
		}
		safe := byteSet{255}
		safe.include(acc)
		reuseCopies(&a, safe)
		count := 0
		for _, n := range a.nodes {
			if n.op == opRLC {
				count++
			}
		}
		want := 10
		if barrier {
			want = 18
		}
		if count != want {
			t.Fatalf("barrier %v: got %d rotates want %d", barrier, count, want)
		}
	}
}

func TestBitBranchCopies(t *testing.T) {
	for _, op := range []string{"JB", "JNB"} {
		for _, changed := range []bool{false, true} {
			var a Asm
			a.Emit("MOVAR", 4)
			a.Jump(op, "join", 0xe2)
			if changed {
				a.Emit("INCR", 4)
			}
			a.Label("join")
			a.Emit("MOVAR", 4)
			var safe = byteSet{255}
			safe.include(acc)
			reuseCopies(&a, safe)
			if (a.nodes[len(a.nodes)-1].op == opMOVAR) != changed {
				t.Fatal(op, changed, a.nodes)
			}
		}
	}
}

func TestValueNumberingSFRBranch(t *testing.T) {
	var a Asm
	a.Emit("MOVAR", 4)
	a.Jump("DJNZ", "join", acc)
	a.Label("join")
	a.Emit("MOVAR", 4)
	safe := byteSet{255}
	safe.include(acc)
	reuseCopies(&a, safe)
	if len(a.nodes) != 4 || a.nodes[3].op != opMOVAR {
		t.Fatal(a.nodes)
	}
}
