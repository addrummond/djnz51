package mcs51

import (
	"fmt"
	"testing"
)

func BenchmarkPromoteGraph(b *testing.B) {
	for _, across := range []bool{false, true} {
		b.Run(fmt.Sprintf("across=%v", across), func(b *testing.B) {
			var a Asm
			a.Label("main")
			for j := range 512 {
				done := fmt.Sprintf("main.%d", j)
				a.emit(opMOVDI, 24, j&255)
				a.emit(opMOVAD, 0x90)
				a.jump(opJZ, done)
				a.emit(opMOVDI, 24, 7)
				a.Label(done)
				if j%3 == 0 {
					a.jump(opLCALL, "f")
				}
				a.emit(opMOVAD, 24)
				a.emit(opMOVDA, 0x90)
			}
			a.emit(opRET)
			a.Label("@end.main")
			a.Label("f")
			a.emit(opMOVAI, 4)
			a.emit(opRET)
			a.Label("@end.f")
			base := Map{FrameBase: map[string]int{"f": 32}}
			var code Asm
			code.refs = bindRegisterLabels(a.nodes)
			info := moveAnalysis{
				safe:    byteSet{^uint64(0), ^uint64(0), 0, 1 << 32},
				inputs:  map[string]byteSet{"main": {}, "f": {}},
				results: map[string]byte{"main": 0, "f": 0},
				slots:   map[string]frame{},
			}
			b.ReportAllocs()
			for b.Loop() {
				code.nodes = append(code.nodes[:0], a.nodes...)
				info.reduce(&code, base, across)
			}
		})
	}
}

func TestCallFrameLiveness(t *testing.T) {
	n := node{op: opLCALL, label: "callee"}
	for _, floor := range []int{0, 8, 63, 64, 65, 127, 128, 240} {
		live, drop := beforeMove(&n, byteSet{}, byteSet{}, map[string]int{"callee": floor})
		if drop {
			t.Fatal("call was dropped")
		}
		for i := range 256 {
			want := i >= 3 && i <= 5 || i >= floor && i < 128
			if live.has(i) != want {
				t.Fatalf("frame at %d, byte %d: want live=%t", floor, i, want)
			}
		}
	}
}

func TestPromotionJoinsAllCallers(t *testing.T) {
	var a Asm
	a.emit(opMOVDI, 32, 7)
	a.jump(opLCALL, "f")
	a.emit(opMOVDI, 32, 9)
	a.jump(opCALL, "f")
	a.emit(opRET)
	a.Label("@end.main")
	a.Label("f")
	a.emit(opMOVAD, 32)
	a.emit(opRET)
	live := make([]byteSet, len(a.nodes)+1)
	for _, i := range []int{1, 3, 6, 7} {
		live[i].include(32)
	}
	live[3].include(7) // R7 is busy only at the second call.
	info := moveAnalysis{inputs: map[string]byteSet{"f": live[6]}, slots: map[string]frame{}}
	info.safe.include(32)
	refs := bindRegisterLabels(a.nodes)
	defer refs.release()
	refs.refresh(a.nodes)
	info.promote(a.nodes, live, make([]bool, len(a.nodes)), refs.positions, nil, map[string]int{"f": 32}, false, new(moveScratch))
	for _, i := range []int{0, 2, 7} {
		n := a.nodes[i]
		if n.args[0] != 6 || (i == 7 && n.op != opMOVAR) || (i != 7 && n.op != opMOVRI) {
			t.Fatalf("node %d: %s %v", i, n.op, n.args)
		}
	}
	if info.slots["f"].incoming[32] != 6 || !info.inputs["f"].has(6) || info.inputs["f"].has(32) {
		t.Fatal("inconsistent callee parameter register")
	}
}
