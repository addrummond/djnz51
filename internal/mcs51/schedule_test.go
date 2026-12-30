package mcs51

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
)

func TestScheduleSharing(t *testing.T) {
	eligible := map[string]bool{"one": true, "two": true}
	var safe byteSet
	safe.include(2)
	safe.include(3)
	safe.include(64)
	build := func(targeted bool) Asm {
		var a Asm
		for _, name := range []string{"one", "two"} {
			a.Label(name)
			if targeted && name == "two" {
				a.Jump("JZ", "two.1")
			}
			a.Emit("MOVDI", 64, 11)
			a.Emit("MOVAI", 9)
			a.Emit("ADDI", 33)
			for i := range 2 {
				reg := 2 + i
				if name == "two" {
					reg = 3 - i
				}
				a.Line(reg)
				a.Emit("MOVRA", reg)
				if i == 0 {
					a.Label(name + ".1")
				}
			}
			a.Emit("RET")
			a.Label("@end." + name)
		}
		return a
	}
	a := build(false)
	if !scheduleSharing(&a, eligible, safe) {
		t.Fatal("missed reversed stores")
	}
	for _, n := range a.nodes {
		if n.op == opMOVRA && n.line != n.args[0] {
			t.Fatal("lost source attribution", n)
		}
	}
	outline(&a, eligible)
	img, _, lst, err := a.Build()
	if err != nil || strings.Count(lst, "LCALL") != 2 || len(img) >= 20 {
		t.Fatalf("failed to share: %v\n%s", err, lst)
	}
	b := build(true)
	scheduleSharing(&b, eligible, safe)
	// The untargeted copy may still move to match the fixed one.
	for i, n := range b.nodes {
		if n.kind == labelNode && n.label == "two.1" {
			if b.nodes[i-1].line != 3 || b.nodes[i+1].line != 2 {
				t.Fatal("crossed an incoming jump")
			}
			return
		}
	}
	t.Fatal("missing target")
}

func TestScheduleBarriers(t *testing.T) {
	var safe byteSet
	for i := range 8 {
		safe.include(i)
	}
	safe.include(acc)
	for _, op := range []node{
		{op: opMOVAD, args: []int{65}}, // Unproven RAM.
		{op: opMOVDA, args: []int{0xfd}},
		{op: opMOVAD, args: []int{acc}},
		{op: opMOVAtR0A}, {op: opMOVXAtDPTRA}, {op: opMOVC},
		{op: opMOVBITC, args: []int{7}}, {op: opMOVCBIT, args: []int{0xd7}},
		{op: opNOP}, {op: opPUSH, args: []int{3}}, {op: opINLINE}, {op: opNone},
		{op: opCLR_A, trap: "assert"}, {op: opJMP, label: "foo"},
	} {
		if _, w := scheduleEffects(op, safe); w != (byteSet{}) {
			t.Errorf("movable barrier %v", op)
		}
	}
}

// Execute both orders of every accepted pair, including explicit
// direct aliases of Rn, with random register values and incoming flags.
func TestSchedulePairs(t *testing.T) {
	var safe byteSet
	for i := range 8 {
		safe.include(i)
	}
	safe.include(64)
	var a Asm
	for _, op := range strings.Fields("MOVRA MOVDA MOVAR MOVAD MOVRI MOVDI MOVRD MOVDR MOVDD MOVAI CLR_A INCR DECR INC DEC INCA DECA CPL_A RL_A RR_A SWAP_A ANLI ORLI XRLI ANL ORL XRL ANLR ORLR XRLR ADD ADDC SUBB ADDR ADDCR SUBBR ADDI ADDCI SUBBI RLC RRC CLR CPLC") {
		op = strings.ReplaceAll(op, "_", " ")
		switch op {
		case "CLR A", "INCA", "DECA", "CPL A", "RL A", "RR A", "SWAP A", "RLC", "RRC", "CLR", "CPLC":
			a.Emit(op)
		case "MOVRI", "MOVDI":
			a.Emit(op, 3, 99)
		case "MOVRD":
			a.Emit(op, 2, 64)
		case "MOVDR":
			a.Emit(op, 64, 3)
		case "MOVDD":
			a.Emit(op, 3, 2)
		default:
			a.Emit(op, 3)
		}
	}
	rng := rand.New(rand.NewSource(51))
	var left, right emu.CPU
	for _, x := range a.nodes {
		xr, xw := scheduleEffects(x, safe)
		if xw == (byteSet{}) {
			t.Fatal("unexpected barrier", x)
		}
		for _, y := range a.nodes {
			yr, yw := scheduleEffects(y, safe)
			if !independent(scheduleOp{read: xr, write: xw}, scheduleOp{read: yr, write: yw}) {
				continue
			}
			for j, c := range []*emu.CPU{&left, &right} {
				seq := Asm{nodes: []node{x, y}}
				if j == 1 {
					seq.nodes[0], seq.nodes[1] = y, x
				}
				img, _, _, err := seq.Build()
				if err != nil {
					t.Fatal(x, y, err)
				}
				for pc, v := range img {
					c.Code[pc] = v
				}
			}
			for range 16 {
				left.Reset()
				right.Reset()
				rng.Read(left.IRAM[:])
				left.SFR[0x60] = byte(rng.Intn(256))
				left.SFR[0x50] = byte(rng.Intn(256)) &^ 0x18
				right.IRAM, right.SFR = left.IRAM, left.SFR
				for range 2 {
					if err := left.Step(); err != nil {
						t.Fatal(err)
					}
					if err := right.Step(); err != nil {
						t.Fatal(err)
					}
				}
				if left.IRAM != right.IRAM || left.SFR != right.SFR {
					t.Fatalf("dependent pair %v %v", x, y)
				}
			}
		}
	}
}
