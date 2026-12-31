package mcs51

import (
	"reflect"
	"slices"
	"testing"
)

func TestLayoutReplay(t *testing.T) {
	// A forward branch at +127 or +128 and a backward branch at -128 or
	// -129 exercise both sides of the signed displacement boundary.
	for _, gap := range []int{126, 127, 128} {
		for _, origin := range []int{0, 0x7fd, 0x7fe, 0x800} {
			makeAsm := func(edited bool) *Asm {
				a := new(Asm)
				a.Org(origin)
				a.Label("main")
				a.Jump("CALL", "helper")
				if edited {
					a.Line(17)
					a.Jump("JC", "end")
				} else {
					a.Jump("JNZ", "end")
				}
				a.Label("loop")
				for range gap {
					a.Emit("NOP")
				}
				a.Label("end")
				a.Jump("JZ", "loop")
				a.Jump("CALL", "helper")
				a.Emit("RET")
				a.Label("@end.main")
				a.Label("large")
				for range 2048 {
					a.Emit("NOP")
				}
				a.Emit("RET")
				a.Label("@end.large")
				a.Label("helper")
				if edited {
					a.Emit("ADDI", 129)
				} else {
					a.Emit("MOVAI", 10)
				}
				a.Emit("RET")
				a.Label("@end.helper")
				return a
			}
			verifyLayout(t, makeAsm(false), makeAsm(true))
		}
	}
}

func verifyLayout(t *testing.T, seed, edited *Asm) {
	t.Helper()
	memo := &searchMemo{seeds: map[digest]savedLayout{}}
	if _, _, _, err := seed.buildOrdered(memo, 0); err != nil {
		t.Fatal(err)
	}
	key, ok := edited.layoutKey()
	record, hit := memo.layouts.Load(key)
	if !ok || !hit {
		t.Fatal("expected matching layout")
	}
	plan := record.(savedLayout)
	img, labels, lst, ok := plan.replay(edited)
	if !ok {
		t.Fatal("replay failed")
	}
	want, syms, listing, err := edited.buildOrdered(nil, 0)
	if err != nil || !equalImage(img, want) || !reflect.DeepEqual(labels, syms) || lst != listing {
		t.Fatalf("order replay mismatch: %v", err)
	}
}

func TestLayoutRetry(t *testing.T) {
	makeAsm := func(op string) *Asm {
		a := new(Asm)
		a.Jump("CALL", "far")
		for range 2043 {
			a.Emit(op)
		}
		a.Jump("CALL", "far")
		a.Emit("RET")
		a.Label("far")
		a.Emit("RET")
		return a
	}
	verifyLayout(t, makeAsm("NOP"), makeAsm("CLR"))
}

func TestLayoutDependencies(t *testing.T) {
	var a Asm
	a.Org(0x800)
	a.Label("main")
	a.Jump("CALL", "main")
	a.Emit("NOP")
	k, ok := a.layoutKey()
	if !ok {
		t.Fatal("missing key")
	}
	for _, edit := range []func([]node){
		func(x []node) { x[0].org-- },
		func(x []node) { x[1].label = "other" },
		func(x []node) { x[2].label = "other" },
		func(x []node) { x[2].op = opJMP },
		func(x []node) { x[3].op = opDB; x[3].args = []int{0} },
		func(x []node) { x[3].op = opMOVAI; x[3].args = []int{0} },
	} {
		b := Asm{nodes: slices.Clone(a.nodes)}
		edit(b.nodes)
		if key, ok := b.layoutKey(); ok && key == k {
			t.Fatal("ignored layout dependency", b.nodes)
		}
	}
	a.Emit("CJNE", 5, -3)
	if _, ok := a.layoutKey(); ok {
		t.Fatal("cached raw displacement")
	}
}

func TestMalformedLayout(t *testing.T) {
	var a Asm
	a.Emit("NOP")
	a.Emit("RET")
	for _, runs := range [][]byte{nil, {0}, {0, 1}, {0, 3}, {0, 1, 0, 1}, {1, 0}, {2, 1}, {128, 128}} {
		if (savedLayout{Runs: runs}).restore(a.nodes, new(Asm)) {
			t.Fatalf("accepted invalid runs %v", runs)
		}
	}
	l := savedLayout{Runs: []byte{0, 2}, Size: 3}
	if _, _, _, ok := l.replay(&a); ok {
		t.Fatal("wrong size")
	}
	l.Size = 2
	l.Retries = 1
	if _, _, _, ok := l.replay(&a); ok {
		t.Fatal("impossible retry")
	}
	l.Retries = 0
	a.nodes[0].args = []int{1}
	if _, _, _, ok := l.replay(&a); ok {
		t.Fatal("accepted invalid operand")
	}
}

func TestCandidateLimit(t *testing.T) {
	best := Output{}
	if candidateLimit(best, 1, -1) != 0 {
		t.Fatal("bounded empty incumbent")
	}
	best.Image = map[uint32]byte{0: 1, 1: 2}
	if candidateLimit(best, 1, -1) != 2 || candidateLimit(best, 1, 0) != 2 || candidateLimit(best, 0, 1) != 3 {
		t.Fatal("incorrect source tie break")
	}
	best.Image[lastFlashAddress+1] = 0
	if candidateLimit(best, 1, 0) != 0 {
		t.Fatal("bounded overflowing incumbent")
	}
}

func TestPruneEquivalentLayout(t *testing.T) {
	makeAsm := func(value int) *Asm {
		a := new(Asm)
		a.Emit("MOVAI", value)
		for range 2050 {
			a.Emit("NOP")
		}
		return a
	}
	m := &searchMemo{seeds: map[digest]savedLayout{}}
	a := makeAsm(42)
	key, ok := a.layoutKey()
	if !ok {
		t.Fatal("missing key")
	}
	img, _, _, err := a.buildOrdered(m, 0)
	if err != nil {
		t.Fatal(err)
	}
	size := len(img)
	for _, cached := range []bool{false, true} {
		if cached {
			v, ok := m.layouts.Load(key)
			if !ok {
				t.Fatal("missing saved score")
			}
			m.seeds[key] = v.(savedLayout)
		}
		if _, _, _, err := makeAsm(43).buildOrdered(m, size); err != errNoGain {
			t.Fatalf("cached %v: failed to prune tie: %v", cached, err)
		}
		got, _, _, err := makeAsm(43).buildOrdered(m, size+1)
		if err != nil || len(got) != size || got[1] != 43 {
			t.Fatalf("cached %v: lost eligible candidate: %v", cached, err)
		}
	}
}

func TestSwitchCompareLayout(t *testing.T) {
	makeAsm := func(count int) *Asm {
		a := new(Asm)
		a.Emit("CJNE", count, 0)
		a.Jump("JNC", "default")
		for range 2050 {
			a.Emit("NOP")
		}
		a.Label("default")
		a.Emit("RET")
		return a
	}
	verifyLayout(t, makeAsm(5), makeAsm(8))
}

func TestLayoutDJNZWidthCutoff(t *testing.T) {
	makeAsm := func(counter int) *Asm {
		a := new(Asm)
		a.Label("loop")
		a.Jump("DJNZ", "loop", counter)
		for range 2048 {
			a.Emit("NOP")
		}
		return a
	}
	seed := &searchMemo{seeds: map[digest]savedLayout{}}
	direct := makeAsm(0x30)
	key, ok := direct.layoutKey()
	if !ok {
		t.Fatal("missing direct layout key")
	}
	img, _, _, err := direct.buildOrdered(seed, 0)
	if err != nil || len(img) != 2051 || img[0] != 0xd5 {
		t.Fatal(len(img), err)
	}
	value, ok := seed.layouts.Load(key)
	if !ok {
		t.Fatal("no saved layout")
	}
	previous := &searchMemo{seeds: map[digest]savedLayout{key: value.(savedLayout)}}
	// A cached three-byte DJNZ cannot rule out a two-byte DJNZ R7.
	for _, m := range []*searchMemo{seed, previous} {
		img, _, _, err := makeAsm(7).buildOrdered(m, 2051)
		if err != nil || len(img) != 2050 || img[0] != 0xdf || img[1] != 0xfe {
			t.Errorf("shorter candidate lost: %d bytes, %v", len(img), err)
		}
	}
	verifyLayout(t, makeAsm(2), makeAsm(7))
	verifyLayout(t, makeAsm(8), makeAsm(0x30))
}
