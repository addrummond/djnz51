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
