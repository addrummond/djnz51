package mcs51

import (
	"maps"
	"strings"
	"testing"
)

func distantHelper() *Asm {
	var a Asm
	a.Label("main")
	for range 4 {
		a.Jump("CALL", "@outline.1")
	}
	a.Emit("RET")
	a.Label("@end.main")
	a.Label("table")
	for range 2048 {
		a.Emit("DB", 17)
	}
	a.Label("@outline.1")
	a.Emit("RET")
	return &a
}

func TestPlaceHelpersNearCallers(t *testing.T) {
	img, labels, lst, err := distantHelper().buildPlaced()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(lst, "ACALL @outline.1") != 4 || labels["@end.main"] != 9 || labels["@outline.1"] != 9 || labels["table"] != 10 || len(img) != 2058 {
		t.Fatal(labels, len(img))
	}
	// The four calls must address the RET at offset 9 in page zero.
	for pc := uint32(0); pc < 8; pc += 2 {
		if img[pc] != 0x11 || img[pc+1] != 9 || img[9] != 0x22 {
			t.Fatalf("bad call to helper at %#x", pc)
		}
	}
	// Compare the packed parallel search and cache replay with the
	// uncompressed search, including labels after scratch buffers return.
	memo := &searchMemo{refineSize: len(img), schedule: true, slots: make(chan struct{}, 3), seeds: map[digest]savedLayout{}}
	for range 2 {
		got, syms, listing, err := distantHelper().placeWith(memo, 0)
		if err != nil || !maps.Equal(img, got) || !maps.Equal(labels, syms) || listing != lst {
			t.Fatalf("helper placement changed: %v, %v", syms, err)
		}
	}
}

func BenchmarkRefinedHelperPlacement(b *testing.B) {
	for b.Loop() {
		memo := &searchMemo{refineSize: 2058, schedule: true}
		if _, _, _, err := distantHelper().placeWith(memo, 0); err != nil {
			b.Fatal(err)
		}
	}
}

func TestPageBound(t *testing.T) {
	// A forced expansion grows the minimum from 130 to 132 bytes.
	makeAsm := func() *Asm {
		a := new(Asm)
		a.Jump("JZ", "end")
		for range 128 {
			a.Emit("NOP")
		}
		a.Label("end")
		return a
	}
	a := makeAsm()
	buf := borrowPageBuffer(len(a.nodes))
	defer buf.release()
	if _, _, _, err := a.measureOrder(buf, 132); err != errNoGain {
		t.Fatal(err)
	}
	if _, _, n, err := makeAsm().measureOrder(buf, 133); err != nil || n != 132 {
		t.Fatal(n, err)
	}
	if _, _, n, err := makeAsm().measureOrder(nil, 130); err != nil || n != 132 {
		t.Fatal("lost seed", n, err)
	}
}

func TestRelaxCascadingBranches(t *testing.T) {
	// Widening the inner branch pushes the outer target past +127.
	// Two labels at that target must both reflect the final layout.
	var a Asm
	a.Jump("JZ", "outer")
	a.Jump("JNZ", "far")
	for range 125 {
		a.Emit("NOP")
	}
	a.Label("outer")
	a.Label("alias")
	for range 10 {
		a.Emit("NOP")
	}
	a.Label("far")
	a.Emit("RET")
	labels, pcs, err := a.relax(0)
	if err != nil {
		t.Fatal(err)
	}
	if labels["outer"] != 133 || labels["alias"] != 133 || labels["far"] != 143 || pcs[1] != 4 {
		t.Fatalf("stale branch addresses: %v second branch at %d", labels, pcs[1])
	}
}

func TestRelaxMovingDetour(t *testing.T) {
	// Both DJNZ and its backward target precede the first widening.
	// Its detour goes forward across a call that grows by one byte.
	var a Asm
	a.Label("back")
	for range 140 {
		a.Emit("NOP")
	}
	a.Jump("DJNZ", "back", 0x31)
	a.Jump("CALL", "far")
	a.Jump("JMP", "back")
	a.Org(0x800)
	a.Label("far")
	a.Emit("RET")
	img, _, _, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	if img[140] != 0xd5 || img[142] != 3 || img[143] != 0x12 || img[146]&31 != 1 {
		t.Fatalf("stale detour: %02x %02x %02x %02x", img[140], img[142], img[143], img[146])
	}
}

func TestBufferedSeed(t *testing.T) {
	for _, count := range []int{1100, 2100} {
		var a Asm
		for range count {
			a.Emit("NOP")
		}
		a.Label("end")
		a.Emit("RET")
		_, labels, _, err := a.placeWith(&searchMemo{}, 0)
		if err != nil || labels["end"] != count {
			t.Fatalf("seed labels after release: %v, %v", labels, err)
		}
		a.Emit("MOVRI", 8, 0)
		if _, _, _, err := a.placeWith(&searchMemo{}, 0); err == nil {
			t.Fatal("accepted an invalid register in the seed")
		}
	}
}

func TestBuildBelowRelaxedSize(t *testing.T) {
	// Each call widens from two bytes to three across the page boundary.
	const size = 4*3 + 1 + 2048 + 1
	if _, _, _, err := distantHelper().buildBelow(size); err != errNoGain {
		t.Fatalf("equal size must lose, got %v", err)
	}
	if img, _, _, err := distantHelper().buildBelow(size + 1); err != nil || len(img) != size {
		t.Fatalf("smaller image rejected: %d bytes, %v", len(img), err)
	}
}
