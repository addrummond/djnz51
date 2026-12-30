package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/asm51"
)

// Check every form against the encoder and independent instruction decoder.
// CALL is the relaxable form. Its shortest encoding is ACALL.
func TestOpcodeMetadata(t *testing.T) {
	for i, info := range instructions {
		op := opcode(i)
		if op == opNone || op == pageSpan || op == opINLINE {
			continue
		}
		t.Run(info.name, func(t *testing.T) {
			if info.name == "" || opcodeByName[info.name] != op {
				t.Fatalf("missing or duplicate mnemonic at %d", i)
			}
			if info.register != opNone && info.register.String() != info.name+"R" {
				t.Errorf("wrong register form %s", info.register)
			}
			if info.immediate != opNone && info.immediate.String() != info.name+"I" {
				t.Errorf("wrong immediate form %s", info.immediate)
			}
			n := node{op: op}
			switch op {
			case opCALL, opJMP, opLJMP, opLCALL, opSJMP, opJZ, opJNZ, opJC, opJNC, opDJNZR0:
				n.label = "dst"
				n.pageBranch = op == opCALL
			case opCJNE, opCJNEA, opDJNZ, opJB, opJNB, opJBC:
				n.label, n.args = "dst", []int{3}
			case opCJNER:
				n.label, n.args = "dst", []int{3, 5}
			case opMOVDD, opMOVDR, opMOVRD, opMOVDI, opMOVRI, opANLDI, opORLDI, opXRLDI:
				n.args = []int{3, 5}
			case opRET, opCLR, opCLR_A, opMOVAtR0A:
			default:
				if info.form != implied {
					n.args = []int{3}
				}
			}
			if directArgs(n) > len(n.args) {
				t.Fatal("too many direct operands")
			}
			b, err := encodeInstruction(n, 0, map[string]int{"dst": 10})
			if err != nil {
				t.Fatal(err)
			}
			if len(b) != n.width() {
				t.Fatalf("width %d, encoding %x", n.width(), b)
			}
			if op != opDB {
				_, size, _ := asm51.Decode(0, append(b, 0, 0))
				if size != len(b) {
					t.Fatalf("decoder width %d, encoding %x", size, b)
				}
			}
		})
	}
}

func TestOpcodeSpelling(t *testing.T) {
	var a Asm
	a.Emit("movAi", 42)
	a.Jump("sJmp", "done")
	a.Label("done")
	a.Emit("ret")
	if _, _, _, err := a.Build(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"typo", "inline"} {
		var b Asm
		b.Line(17)
		b.Jump(name, "somewhere")
		if _, _, _, err := b.Build(); err == nil || !strings.Contains(err.Error(), `line 17: unsupported instruction "`+strings.ToUpper(name)+`"`) {
			t.Errorf("unexpected diagnostic: %v", err)
		}
	}
}
