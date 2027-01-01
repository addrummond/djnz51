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

func TestSurveyPageCost(t *testing.T) {
	for _, n := range []int{8, 2046, 2049, 4096} {
		makeAsm := func() *Asm {
			var a Asm
			a.Jump("LJMP", "main")
			a.Org(0x80)
			a.Label("main")
			for range 6 {
				a.Jump("CALL", "f")
			}
			a.Emit("RET")
			a.Label("@end.main")
			a.Label("pad")
			for range n {
				a.Emit("NOP")
			}
			a.Label("@end.pad")
			a.Label("f")
			a.Emit("RET")
			a.Label("@end.f")
			return &a
		}
		image, _, _, err := makeAsm().buildPlaced()
		if err != nil {
			t.Fatal(err)
		}
		want := pageCost{size: len(image)}
		for addr := range image {
			want.end = max(want.end, int(addr)+1)
		}
		m := &searchMemo{seeds: map[digest]savedLayout{}, stats: NewBuildStats()}
		for range 2 {
			got, err := makeAsm().measurePages(m, 0)
			if err != nil || got != want {
				t.Fatalf("padding %d: got %+v, %v, want %+v", n, got, err, want)
			}
		}
		for _, memo := range []*searchMemo{new(searchMemo), m} {
			if _, err := makeAsm().measurePages(memo, want.size); err != errNoGain {
				t.Fatalf("padding %d: expected cutoff, got %v", n, err)
			}
			if got, err := makeAsm().measurePages(memo, want.size+1); err != nil || got != want {
				t.Fatalf("padding %d: lost tie: %+v, %v", n, got, err)
			}
		}
		if n > 2048 {
			// A size mismatch can reuse the ordinary plan, while a matching
			// size must still explore the biased page orders.
			hits := m.stats.layoutHits.Load()
			m.refineSize = want.size + 1
			got, _, _, e := makeAsm().placeWith(m, 0)
			if e != nil || !maps.Equal(got, image) || m.stats.layoutHits.Load() == hits {
				t.Fatalf("missed ordinary layout outside the gate: %v", e)
			}
			m.refineSize = want.size
			calls := m.stats.orderSearch.calls.Load()
			if _, _, _, e := makeAsm().placeWith(m, 0); e != nil || m.stats.orderSearch.calls.Load() == calls {
				t.Fatalf("skipped refinement at the gate: %v", e)
			}
		}
		if n > 2048 && m.stats.layoutHits.Load() == 0 {
			t.Fatal("expected layout replay")
		}
	}
}

func TestSurveyBackwardOrigin(t *testing.T) {
	for _, origin := range []int{1, 2, 3} {
		var a Asm
		a.Org(2)
		a.Emit("NOP")
		a.Org(origin)
		a.Emit("NOP")
		cost, err := a.measurePages(new(searchMemo), 0)
		if origin == 2 {
			if err == nil {
				t.Fatal("overlap accepted")
			}
		} else if err != nil || cost.size != 2 || cost.end != max(3, origin+1) {
			t.Fatal(cost, err)
		}
	}
}

func TestSurveyBoundRequiresValidLayout(t *testing.T) {
	var a Asm
	a.Jump("CALL", "missing")
	for range 2100 {
		a.Emit("NOP")
	}
	if _, err := a.measurePages(new(searchMemo), 5); err == nil || err == errNoGain {
		t.Fatalf("undefined target: %v", err)
	}
}

func TestSurveyMinimumSize(t *testing.T) {
	var a Asm
	a.Org(0x100)
	a.Jump("CALL", "far")
	a.Jump("JC", "far")
	a.Org(0x1800)
	a.Label("far")
	a.Emit("RET")
	if _, _, _, err := a.measureOrder(nil, 0); err != nil {
		t.Fatal(err)
	}
	if got := a.minimumSize(); got != 5 {
		t.Fatalf("short call, relative branch and RET need 5 bytes, got %d", got)
	}
}

func TestPackedMarkersAndTables(t *testing.T) {
	var a, packed, expanded Asm
	a.Label("main")
	a.Label("main.1")
	a.Label("main.2")
	a.Emit("MOVAI", 4)
	a.Jump("JZ", "main.3")
	a.Label("main.3")
	a.Emit("RET")
	a.Label("@end.main")
	a.Label("table.0")
	for i := range 128 {
		a.Emit("DB", i)
	}
	a.packPages(&packed)
	if len(packed.nodes) != 9 || packed.nodes[1].spanCount() != 3 ||
		packed.nodes[3].label != "main.3" || packed.nodes[6].label != "table.0" ||
		packed.nodes[7].op != opDB || packed.nodes[8].spanCount() != 127 {
		t.Fatalf("unexpected packed stream of %d nodes", len(packed.nodes))
	}
	packed.expandPages(&a, &expanded)
	image, labels, listing, err := expanded.Build()
	want, syms, text, fail := a.Build()
	if err != nil || fail != nil || listing != text || !maps.Equal(image, want) || !maps.Equal(labels, syms) {
		t.Fatalf("packed table or markers changed: %v %v", err, fail)
	}
}

func TestPackedMarkersFollowBranch(t *testing.T) {
	var a, packed, expanded, restored Asm
	a.Org(0x7fd)
	a.Label("main")
	a.Label("main.1")
	a.Label("main.2")
	a.Line(17)
	a.Jump("CALL", "far")
	a.Line(18)
	a.Emit("RET")
	a.Label("far")
	a.Emit("RET")
	a.packPages(&packed)
	if len(packed.nodes) != 6 || packed.nodes[2].spanCount() != 3 || packed.nodes[2].ordinal != 2 {
		t.Fatal("source-only labels should travel with the call")
	}
	// The short call would return to 0x7ff but targets 0x800.
	if _, _, _, err := packed.measureOrder(nil, 0); err != nil {
		t.Fatal(err)
	}
	packed.expandPages(&a, &expanded)
	if len(expanded.nodes) != 8 || !expanded.nodes[4].longBranch || expanded.nodes[4].line != 17 || expanded.nodes[4].pageMarkers != 0 {
		t.Fatal("lost branch width or source location")
	}
	img, labels, listing, err := expanded.Build()
	if err != nil || img[0x7fd] != 0x12 || labels["far"] != 0x801 || labels["main.1"] != 0x7fd || labels["main.2"] != 0x7fd {
		t.Fatal(labels, err)
	}
	plan := saveLayout(digest{}, pageOrder{asm: &packed}, 0, len(img))
	if !plan.restore(a.nodes, &restored) || len(restored.nodes) != 8 {
		t.Fatal("incomplete permutation")
	}
	if restored.nodes[4].line != 17 || restored.nodes[4].longBranch {
		t.Fatal("cached permutation must relax the current instructions")
	}
	other, names, text, fail := restored.Build()
	if fail != nil || !maps.Equal(img, other) || !maps.Equal(labels, names) || listing != text {
		t.Fatal("saved permutation changed expanded output", fail)
	}
}

// Measure a reordered stream against ordinary assembly, including short
// register DJNZ, a detour through a JMP and a page-crossing call.
func TestPageStepRelaxation(t *testing.T) {
	for _, origin := range []int{0, 2029, 2044, 4092, 0xff60} {
		for _, gap := range []int{0, 124, 126, 130, 2048} {
			var a Asm
			a.Org(origin)
			a.Label("entry")
			a.jump(opCALL, "dst")
			a.jump(opDJNZ, "dst", 3)
			a.jump(opJBC, "dst", 17)
			a.jump(opJMP, "dst")
			a.jump(opJNZ, "dst")
			start := len(a.nodes)
			a.Label("dst")
			a.jump(opCJNEA, "entry", 43)
			a.emit(opRET)
			cut := len(a.nodes)
			for range gap {
				a.emit(opNOP)
			}
			o := pageOrder{asm: &a}
			o.prepare(&o.steps, false)
			b := a.owner.borrowOrder(len(a.nodes))
			steps := append(b.steps[:0], o.steps[:start]...)
			steps = append(steps, o.steps[cut:]...)
			steps = append(steps, o.steps[start:cut]...)
			var full Asm
			for _, n := range steps {
				full.nodes = append(full.nodes, a.nodes[n.index])
			}
			got := b.measure(&a, steps, 0)
			names, pcs, size, err := full.measureOrder(nil, 0)
			if (got.asm == nil) != (err != nil) || err == nil && (size != got.size || names.end != got.symbols.end) {
				t.Fatalf("origin %d, gap %d: compact %d, ordinary %d, %v", origin, gap, got.size, size, err)
			}
			if err == nil {
				for i, n := range full.nodes {
					if n.kind != orgNode && (got.steps[i].branchForm != n.branchForm || got.symbols.pcs[i] != pcs[i]) {
						t.Fatalf("origin %d gap %d: different form or PC for node %d", origin, gap, i)
					}
				}
			}
			b.release()
		}
	}
}
