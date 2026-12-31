package mcs51

import (
	"encoding/binary"
	"reflect"
	"slices"
	"testing"
)

func TestSearchCacheRecords(t *testing.T) {
	// Include a pinned entry point, negative deltas and indices above 127.
	perm := binary.AppendVarint(nil, 400)
	for range 399 {
		perm = binary.AppendVarint(perm, -1)
	}
	if p, ok := unpackOrder(perm, 401, 1); !ok || p[0] != 400 || p[399] != 1 {
		t.Fatal("bad permutation")
	}
	s := savedSearch{
		Paths:   []savedFact{{digest{1}, []byte(`[["main","work"]]`)}},
		Scores:  []savedScore{{digest{14}, 512}},
		Facts:   []savedFact{{digest{12}, []byte{1, 2, 3, 4, 5, 6, 7, 8}}},
		Layouts: []savedLayout{{Key: digest{11}, Size: 65536, Retries: 2, Runs: []byte{2, 2, 0, 2}}},
		Orders:  []savedOrder{{digest{22}, perm}, {digest{33}, []byte{}}},
	}
	cache := buildCache{dir: t.TempDir()}
	var got savedSearch
	cache.write(digest{42}, s)
	if !cache.read(digest{42}, &got) || !reflect.DeepEqual(got, s) {
		t.Fatal("project cache did not round-trip")
	}
	full := s.encode(maxEntry)
	for n := range len(full) {
		var partial savedSearch
		b := s.encode(n)
		if len(b) > n || !partial.decode(b) || !slices.Equal(b, full[:len(b)]) {
			t.Fatalf("invalid prefix for budget %d", n)
		}
		if n > len(b) && partial.decode(full[:n]) {
			t.Fatalf("accepted truncated record at %d", n)
		}
		if len(partial.Orders) > 0 && len(partial.Layouts) == 0 {
			t.Fatal("dropped layouts before orders")
		}
	}
}

func TestLayoutFixedRun(t *testing.T) {
	makeAsm := func(edit, split bool) *Asm {
		a := new(Asm)
		a.Jump("CALL", "helper")
		for range 2048 {
			a.Emit("NOP")
		}
		if edit {
			a.Emit("MOVAR", 6)
		} else {
			a.Emit("MOVAD", 80)
		}
		if split {
			a.Label("target")
		}
		if edit {
			a.Emit("SUBB", 80)
		} else {
			a.Emit("SUBBR", 6)
		}
		a.Jump("JC", "helper")
		a.Label("helper")
		a.Emit("RET")
		return a
	}
	verifyLayout(t, makeAsm(false, false), makeAsm(true, false))
	k, _ := makeAsm(false, true).layoutKey()
	if changed, _ := makeAsm(true, true).layoutKey(); changed == k {
		t.Fatal("ignored a label moving within a fixed run")
	}
}

func TestRefinedLayoutCache(t *testing.T) {
	build := func(m *searchMemo, imm int) Output {
		var a Asm
		a.Jump("CALL", "helper")
		for range 2044 {
			a.Emit("NOP")
		}
		a.Label("helper")
		a.Emit("MOVAI", imm)
		a.Emit("RET")
		img, labels, lst, err := a.buildOrdered(m, 0)
		if err != nil {
			t.Fatal(err)
		}
		return Output{Image: img, Map: Map{Code: labels}, Listing: lst}
	}
	cache := &searchMemo{seeds: map[digest]savedLayout{}}
	size := len(build(cache, 1).Image)
	for _, schedule := range []bool{false, true} {
		m := &searchMemo{parent: cache, refineSize: size, schedule: schedule}
		build(m, 1)
		cache.layouts.Range(func(k, v any) bool { cache.seeds[k.(digest)] = v.(savedLayout); return true })
		if want := 2 + int(boolValue(schedule)); len(cache.seeds) != want {
			t.Fatalf("got %d search keys, want %d", len(cache.seeds), want)
		}
		got := build(m, 2)
		want := build(&searchMemo{refineSize: size, schedule: schedule}, 2)
		compareArtifacts(t, got, want)
	}
}

func TestOrderCacheHitSource(t *testing.T) {
	all := []*routine{{size: 1}, {addr: 1, size: 1}}
	key := orderKey(all, 0)
	m := &searchMemo{stats: NewBuildStats(), previous: map[digest][]byte{key: nil}}
	for range 2 {
		if m.order(all, 0) {
			t.Fatal("unexpected move")
		}
	}
	s := m.stats
	if s.orderKeys.calls.Load() != 2 || s.orderHits.Load() != 2 || s.orderReuse.previous.Load() != 1 || s.orderReuse.local.Load() != 1 {
		t.Fatal("second lookup should use the local copy")
	}
}
