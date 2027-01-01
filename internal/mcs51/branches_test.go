package mcs51

import (
	"strings"
	"testing"
)

func TestSimplifyBranches(t *testing.T) {
	for _, shared := range []bool{false, true} {
		var a Asm
		if shared {
			a.Jump("JC", "other")
		}
		a.Jump("JZ", "yes")
		a.Label("other")
		a.Jump("JMP", "no")
		a.Label("yes")
		a.Emit("NOP")
		a.Jump("JMP", "no")
		a.Label("no")
		a.Emit("NOP")
		a.Emit("RET")
		simplifyBranches(&a)
		_, _, s, err := a.Build()
		if err != nil {
			t.Fatal(err)
		}
		if shared {
			if strings.Count(s, "SJMP") != 1 || !strings.Contains(s, "JZ yes") {
				t.Fatal(s)
			}
		} else if strings.Contains(s, "SJMP") || !strings.Contains(s, "JNZ no") {
			t.Fatal(s)
		}
	}
}

func TestSimplifyWideReturn(t *testing.T) {
	var a Asm
	a.Jump("JMP", "done")
	a.Emit("NOP")
	a.Label("done")
	a.Emit("RET")
	a.nodes[3].callLive = 0xff
	simplifyBranches(&a)
	if n := a.nodes[0]; n.op != opRET || liveBefore(&n, 0) != 0xff {
		t.Fatal(n)
	}
}

func TestRegisterLabelsAfterInversion(t *testing.T) {
	var a Asm
	a.Emit("ADDI", 1)
	a.Jump("JZ", "skip")
	a.sourceLabel("line")
	a.Jump("JMP", "use")
	a.sourceLabel("skip")
	a.Emit("RET")
	a.sourceLabel("use")
	a.Emit("RLC")
	a.Emit("RET")
	a.refs = bindRegisterLabels(a.nodes)
	if !a.nodes[2].marker || a.nodes[4].marker || a.nodes[6].marker {
		t.Fatal("only untargeted source positions are markers")
	}
	for range 2 {
		simplifyBranches(&a)
		forwardRegisters(&a)
		peephole(&a)
		if n := a.nodes[1]; n.op != opJNZ || n.label != "use" || n.ordinal != a.nodes[5].ordinal {
			t.Fatalf("incorrect destination after inversion: %+v", n)
		}
		if a.refs.targets[a.nodes[3].ordinal] || !a.refs.targets[a.nodes[5].ordinal] {
			t.Fatal("expected only use to remain targeted")
		}
		if a.nodes[0].op != opADDI {
			t.Fatal("carry needed by RLC was discarded")
		}
	}
}
