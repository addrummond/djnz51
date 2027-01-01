package mcs51

import (
	"math/rand"
	"slices"
	"strings"
	"testing"
)

func TestPlaceFunctionsNearFallthroughMain(t *testing.T) {
	var a Asm
	a.Jump("LJMP", "@start")
	a.Org(0x800)
	a.Label("@start")
	a.Emit("CLR")
	a.Label("main")
	for range 4 {
		a.Jump("CALL", "small")
	}
	a.Jump("JMP", "main")
	a.Label("@end.main")
	a.Label("large")
	for range 2048 {
		a.Emit("NOP")
	}
	a.Emit("RET")
	a.Label("@end.large")
	a.Label("small")
	a.Emit("RET")
	a.Label("@end.small")
	a.Label("@irq.tick")
	a.Jump("CALL", "large")
	a.Emit("RETI")
	a.Label("table")
	a.Emit("DB", 17)
	img, labels, lst, err := a.buildPlaced()
	if err != nil {
		t.Fatal(err)
	}
	if labels["@start"] != 0x800 || labels["main"] != 0x801 || labels["@end.main"] != labels["small"] || labels["@end.large"] != labels["@irq.tick"] || img[uint32(labels["table"])] != 17 || strings.Count(lst, "ACALL small") != 4 {
		t.Fatal(labels)
	}
}

func TestRetryCallAfterPageExpansion(t *testing.T) {
	var a Asm
	a.Jump("CALL", "far")
	for range 2043 {
		a.Emit("NOP")
	}
	// The next PC is initially 0x7ff. The first LCALL moves it to
	// 0x800, on the same page as its target.
	a.Jump("CALL", "far")
	a.Emit("RET")
	a.Label("far")
	a.Emit("RET")
	img, labels, lst, err := a.buildPlaced()
	if err != nil {
		t.Fatal(err)
	}
	if labels["far"] != 0x801 || len(img) != 0x802 || strings.Count(lst, "ACALL far") != 1 || strings.Count(lst, "LCALL far") != 1 {
		t.Fatal(labels, len(img))
	}
}

func TestClusterInteriorTail(t *testing.T) {
	var a Asm
	a.Label("main")
	a.Jump("JMP", "@tail.1")
	a.Label("@end.main")
	a.Label("large")
	for range 2048 {
		a.Emit("NOP")
	}
	a.Emit("RET")
	a.Label("@end.large")
	a.Label("small")
	a.Emit("CLR A")
	a.Label("@tail.1")
	a.Emit("RET")
	a.Label("@end.small")
	_, syms, lst, err := a.buildPlaced()
	if err != nil || syms["@tail.1"] != syms["small"]+1 || !strings.Contains(lst, "SJMP @tail.1") {
		t.Fatal(syms, err)
	}
}

// An adjacent routine with no calls displaces just the tested endpoints.
func moveBySwap(r *routine, delta int) int {
	if delta < 0 {
		return swapRoutines(&routine{addr: r.addr + delta, size: -delta}, r)
	}
	return swapRoutines(r, &routine{addr: r.addr + r.size, size: delta})
}

func TestMovePageScore(t *testing.T) {
	// Include the return address exactly one byte beyond the last byte
	// of a routine, and an incoming jump into its shared tail.
	for _, addr := range []int{0x7f7, 0x7f8, 0x7f9, 0x800, 0x808} {
		for _, delta := range []int{-2048, -9, -1, 0, 1, 9, 2048} {
			if addr+delta < 0 {
				continue
			}
			r := &routine{addr: addr, size: 8}
			other := &routine{addr: 0x810, size: 4}
			r.connect(other, 8, 0)
			other.connect(r, 2, 7)
			score := func() int {
				count := 0
				if (r.addr+8)>>11 == other.addr>>11 {
					count++
				}
				if (other.addr+2)>>11 == (r.addr+7)>>11 {
					count++
				}
				return count
			}
			before := score()
			if gain := moveBySwap(r, delta); r.addr != addr+delta || gain != score()-before {
				t.Fatalf("move from %x by %d: address %x, gain %d, want %d", addr, delta, r.addr, gain, score()-before)
			}
		}
	}
}

// Compare each sweep with a full rescore of every insertion, including
// calls to and from the pinned prefix and jumps into a routine's interior.
func TestInsertionScores(t *testing.T) {
	var graph clusterScratch
	rng := rand.New(rand.NewSource(51))
	for trial := range 200 {
		n, span := 3+rng.Intn(10), 2800
		if trial%10 == 0 {
			n, span = 35, 100
		}
		all := make([]*routine, n)
		pc := rng.Intn(2048)
		if trial%10 == 0 {
			// Exercise both signs of the bias around page zero.
			pc = trial%128 - 64
		}
		for i := range all {
			r := &routine{size: 2 + rng.Intn(span), addr: pc}
			if trial%10 == 0 && i == 0 {
				r.size = 2
			}
			all[i] = r
			pc += r.size
		}
		type edge struct {
			caller, callee *routine
			after, offset  int
		}
		var edges []edge
		for range 3 * len(all) {
			a, b := all[rng.Intn(len(all))], all[rng.Intn(len(all))]
			if a == b {
				continue
			}
			c := edge{a, b, 2 + rng.Intn(a.size-1), rng.Intn(b.size)}
			a.connect(b, c.after, c.offset)
			edges = append(edges, c)
		}
		addr := make(map[*routine]int, len(all))
		addr[all[0]] = all[0].addr
		score := func(order []*routine) int {
			pc := all[1].addr
			for _, r := range order {
				addr[r] = pc
				pc += r.size
			}
			hits := 0
			for _, c := range edges {
				if (addr[c.caller]+c.after)>>11 == (addr[c.callee]+c.offset)>>11 {
					hits++
				}
			}
			return hits
		}
		want := slices.Clone(all[1:])
		initial := score(want)
		for range 3 {
			before := score(want)
			for _, r := range all[1:] {
				best := score(want)
				i := slices.Index(want, r)
				rest := slices.Delete(slices.Clone(want), i, i+1)
				for at := range want {
					order := slices.Insert(slices.Clone(rest), at, r)
					if value := score(order); value > best {
						best, want = value, order
					}
				}
			}
			if score(want) == before {
				break
			}
		}
		improved := score(want) > initial
		got := slices.Clone(all[1:])
		if graph.orderRoutines(got) != improved || !slices.Equal(got, want) {
			t.Fatalf("trial %d: incorrect insertion order", trial)
		}
		for _, r := range got {
			if r.addr != addr[r] {
				t.Fatalf("trial %d: stale address for %d", trial, slices.Index(all, r))
			}
		}
	}
}

// A call graph straddling 0x800. The first clustering settles on a
// local maximum. A different estimate moves enough calls together
// that the group fits once the actual branch widths are known.
func TestRefinePageOrder(t *testing.T) {
	build := func(refine int, scheduled bool) (int, int) {
		var a Asm
		for range 1980 {
			a.Emit("NOP")
		}
		names := []string{"main", "b", "c", "d", "e", "f", "g", "h"}
		graph := []string{"eedf", "cccg", "ehge", "ehggeef", "fhhhh", "ghh", "hhhhh", ""}
		for j, calls := range graph {
			a.Label(names[j])
			for _, call := range calls {
				a.Jump("CALL", string(call))
			}
			a.Emit("RET")
			a.Label("@end." + names[j])
		}
		img, labels, lst, err := a.placeWith(&searchMemo{refineSize: refine, schedule: scheduled}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if labels["main"] != 1980 {
			t.Fatal("moved fallthrough entry")
		}
		// Decode each call using the page of the following instruction.
		for j, calls := range graph {
			pc := uint32(labels[names[j]])
			for _, call := range calls {
				var dst uint32
				switch op := img[pc]; {
				case op == 0x12:
					dst = uint32(img[pc+1])<<8 | uint32(img[pc+2])
					pc += 3
				case op&31 == 0x11:
					dst = (pc+2)&^0x7ff | uint32(op>>5)<<8 | uint32(img[pc+1])
					pc += 2
				default:
					t.Fatalf("expected call at %#x, got %#x", pc, op)
				}
				if int(dst) != labels[string(call)] {
					t.Fatalf("call to %c targets %#x, want %#x", call, dst, labels[string(call)])
				}
			}
			if img[pc] != 0x22 {
				t.Fatalf("missing RET at %#x", pc)
			}
		}
		return len(img), strings.Count(lst, "ACALL ")
	}
	size, short := build(0, false)
	got, calls := build(size, false)
	if wide, _ := build(size, true); wide > got {
		t.Fatalf("wider search lost the incumbent: %d > %d", wide, got)
	}
	if got >= size || calls-short != size-got {
		t.Fatalf("size %d -> %d, short calls %d -> %d", size, got, short, calls)
	}
}

// Compare the indexed range against all edges, including multiple calls
// to the same entry, exact page ends and jumps spanning several pages.
func TestIndexedPageMoves(t *testing.T) {
	r := &routine{size: 2047}
	for i, offset := range []int{2047, 0, 64, 64, 63, 0, 1, 127, 128, 511, 512, 1023, 1024, 1983, 1984, 2046, 0} {
		other := &routine{addr: (i%4)*2048 - 2, size: 8}
		other.connect(r, 2, offset)
	}
	r.indexCalls()
	if !r.indexed {
		t.Fatal("missing call index")
	}
	score := func(addr int) int {
		count := 0
		for _, c := range r.calls {
			if (addr+int(c.local))>>11 == (c.other.addr+int(c.remote))>>11 {
				count++
			}
		}
		return count
	}
	for addr := 0; addr < 2048; addr++ {
		for _, delta := range []int{-4097, -64, -1, 0, 1, 63, 2048, 4097} {
			r.addr = addr
			want := score(addr+delta) - score(addr)
			if got := moveBySwap(r, delta); got != want || r.addr != addr+delta {
				t.Fatalf("move %d by %d: gain %d, want %d, address %d", addr, delta, got, want, r.addr)
			}
		}
	}
}

func TestNearbyHelperPageTies(t *testing.T) {
	var a, alt Asm
	a.Label("main")
	a.Jump("CALL", "@outline.1")
	a.Jump("CALL", "@outline.2")
	a.Emit("RET")
	a.Label("@end.main")
	a.Label("leaf")
	a.Emit("RET")
	a.Label("@end.leaf")
	a.Org(0x900)
	a.Label("other")
	a.Jump("CALL", "@outline.1")
	a.Jump("CALL", "@outline.2")
	a.Jump("CALL", "@outline.2")
	a.Emit("RET")
	a.Label("@end.other")
	a.Label("table")
	a.Emit("DB", 42)
	for _, name := range []string{"@outline.1", "@outline.2", "@outline.3"} {
		a.Label(name)
		a.Emit("RET")
	}
	labels, _, _, err := a.measureOrder(nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if a.nearbyHelpers(labels, &alt) == nil {
		t.Fatal("missing helper order")
	}
	_, syms, _, err := alt.Build()
	if err != nil {
		t.Fatal(err)
	}
	// A tie picks the first eligible gap. The uncalled helper remains
	// after the table, while the second helper follows its two callers.
	if syms["@outline.1"] != syms["@end.main"] || syms["leaf"] != syms["@outline.1"]+1 ||
		syms["@outline.2"] != syms["@end.other"] || syms["@outline.3"] != syms["table"]+1 {
		t.Fatalf("unexpected helper order: %v", syms)
	}
}
