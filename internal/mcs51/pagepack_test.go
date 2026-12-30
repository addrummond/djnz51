package mcs51

import (
	"fmt"
	"maps"
	"testing"
)

func TestPackedPageEquivalence(t *testing.T) {
	for _, prefix := range []int{0, 491, 1010, 1980, 2047} {
		build := func(m *searchMemo) Output {
			var a Asm
			a.Org(prefix)
			a.Label("main")
			for j := range 32 {
				a.Jump("CALL", fmt.Sprintf("f%d", j*11%32))
			}
			a.Emit("RET")
			a.Label("@end.main")
			for j := range 32 {
				f := fmt.Sprintf("f%d", j)
				a.Label(f)
				a.Jump("JC", f+".9")
				for k := range 54 + j {
					a.Label(fmt.Sprintf("%s.%d", f, k))
					a.Emit("MOVAI", k)
				}
				a.Jump("JMP", f+".1")
				a.Label("@end." + f)
			}
			img, labels, lst, err := a.placeWith(m, 0)
			if err != nil {
				t.Fatal(err)
			}
			return Output{Image: img, Map: Map{Code: labels}, Listing: lst}
		}
		want := build(nil)
		memo := &searchMemo{seeds: map[digest]savedLayout{}}
		for range 2 {
			got := build(memo)
			if got.Listing != want.Listing || !maps.Equal(got.Image, want.Image) || !maps.Equal(got.Map.Code, want.Map.Code) {
				t.Fatalf("packing changed layout with prefix %d", prefix)
			}
		}
	}
}

func TestPackedBranchBindings(t *testing.T) {
	buf := borrowPageBuffer(512)
	defer buf.release()
	for _, origin := range []int{0, 2045, 2046, 2047} {
		for _, gap := range []int{123, 124, 125, 126, 127, 128} {
			for _, target := range []string{"start", "end"} {
				var a, packed Asm
				a.Org(origin)
				a.Label("start")
				a.Jump("JC", "end")
				for range gap {
					a.Emit("NOP")
				}
				a.Label("end")
				a.Jump("JNZ", "start")
				a.Jump("CALL", target)
				a.Emit("RET")
				a.packPages(&packed)
				resizeScratch(&buf.positions, len(packed.nodes)+1)
				labels, _, size, err := packed.measureOrder(buf, 0)
				want, _, bytes, other := a.measureOrder(nil, 0)
				if err != nil || other != nil || size != bytes || !maps.Equal(packedNames(&packed, labels), want.names) {
					t.Fatalf("origin %d gap %d target %s: %v %v %d %d %v %v", origin, gap, target, labels, want, size, bytes, err, other)
				}
			}
		}
	}
}

func TestPackedSymbolOperands(t *testing.T) {
	var a, packed Asm
	a.Label("start")
	a.Jump("MOVDPTR", "table")
	a.Jump("CALL", "start")
	a.Jump("JMP", "done")
	a.Label("table")
	a.Emit("DB", 42)
	a.Label("done")
	a.Emit("RET")
	a.packPages(&packed)
	buf := borrowPageBuffer(len(packed.nodes))
	defer buf.release()
	resizeScratch(&buf.positions, len(packed.nodes)+1)
	// Exchange the table and return after binding. The symbol numbers
	// still refer to the original definitions, whose PCs have moved.
	for _, nodes := range [][]node{packed.nodes, a.nodes} {
		nodes[4], nodes[6] = nodes[6], nodes[4]
		nodes[5], nodes[7] = nodes[7], nodes[5]
	}
	buf.labels["table"] = 0x1234
	got, _, size, err := packed.measureOrder(buf, 0)
	want, _, total, other := a.measureOrder(nil, 0)
	if err != nil || other != nil || size != total || !maps.Equal(packedNames(&packed, got), want.names) {
		t.Fatalf("packed %v %d %v, full %v %d %v", got, size, err, want, total, other)
	}
}

func packedNames(a *Asm, syms pageSymbols) map[string]int {
	names := map[string]int{}
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.kind == labelNode {
			names[n.label] = syms.address(n)
		}
	}
	return names
}
