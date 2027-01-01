package mcs51

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestScoreClasses(t *testing.T) {
	key := func(x, y, delta int, eligible bool) digest {
		var a Asm
		a.Label("main")
		a.Emit("MOVDI", 55, x)
		a.Emit("MOVDI", 55, y)
		a.Emit("XRLI", delta)
		a.Emit("RET")
		k, ok := a.scoreKey(map[string]bool{"main": eligible})
		if !ok {
			t.Fatal("no key")
		}
		return k
	}
	k := key(10, 11, 3, true)
	if k != key(12, 11, 3, true) {
		t.Fatal("independent substitution")
	}
	for _, other := range []digest{key(11, 11, 3, true), key(129, 11, 3, true), key(10, 11, 4, true), key(10, 11, 3, false)} {
		if k == other {
			t.Fatal("missing cost dependency")
		}
	}
}

func TestLocalCodeCostKeys(t *testing.T) {
	p := &ir.Program{Funcs: []ir.Func{{Name: "main"}}}
	slots := map[string]frame{"main": {}}
	keys := func(local, value int) [3]digest {
		t.Helper()
		var a Asm
		a.Label("main")
		a.Label("loop")
		a.emit(opADDI, value)
		a.jump(opDJNZR0, "loop")
		a.emit(opRET)
		if local >= 0 {
			a.nodes[local].localCode = true
		}
		var result [3]digest
		for i, promoted := range []bool{false, true} {
			key, _, ok := a.registerKey(p, Map{}, slots, nil, promoted, nil, &registerContext{})
			if !ok {
				t.Fatal("missing register key")
			}
			result[i] = key
		}
		score, ok := a.scoreKey(map[string]bool{"main": true})
		if !ok {
			t.Fatal("missing outline key")
		}
		result[2] = score
		return result
	}
	plain, label, add := keys(-1, 42), keys(1, 42), keys(2, 42)
	for i := range plain {
		if plain[i] == label[i] || plain[i] == add[i] || label[i] == add[i] {
			t.Fatalf("key %d ignored a local code boundary", i)
		}
	}
	if add != keys(2, 43) {
		t.Fatal("renaming an independent immediate prevented reuse")
	}
}

func TestIncrementalScores(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	for step, n := range []int{10, 11, 12, 129, 13} {
		var s strings.Builder
		fmt.Fprint(&s, "volatile unsigned char sink;")
		for j := 0; j < 6; j++ {
			fmt.Fprintf(&s, "void f%d(void){sink=%d;sink=%d;}", j, n, j+12)
		}
		fmt.Fprintf(&s, "void main(void){%s f0();f1();f2();f3();f4();f5();}", strings.Repeat("__djnz51_nop();", 2050))
		units := []ir.Unit{{Name: "main.c", Source: []byte(s.String())}}
		stats := NewBuildStats()
		got, err := c.measure(units, Options{Stats: stats})
		if err != nil {
			t.Fatal(err)
		}
		want, err := (buildCache{}).measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, got, want)
		if step == 1 && stats.rejected.Load() == 0 {
			t.Fatal("no losing scores reused")
		}
	}
}

func TestScoreWordAddresses(t *testing.T) {
	key := func(addr int) digest {
		var a Asm
		a.Emit("MOVDPTR", addr)
		a.Emit("MOVAI", 11)
		k, ok := a.scoreKey(nil)
		if !ok {
			t.Fatal("word operand disabled score reuse")
		}
		return k
	}
	if key(514) == key(2) || key(514) == key(515) {
		t.Fatal("lost part of DPTR")
	}
}

func TestScoreIsolatedLoad(t *testing.T) {
	key := func(v int, left, right string, third bool) digest {
		var a Asm
		a.Emit("ADDI", 13)
		a.Emit("MOVRA", 6)
		a.Emit("MOVRI", 3, 37)
		a.Emit("ORLI", 42)
		a.Emit(left, 13)
		a.Emit("MOVRA", 6)
		a.Label("site")
		a.Emit("MOVRI", 3, v)
		a.Emit(right, 42)
		if third {
			a.Emit("MOVRI", 3, 37)
		}
		k, ok := a.scoreKey(nil)
		if !ok {
			t.Fatal("missing score")
		}
		return k
	}
	for _, tc := range []struct {
		left, right string
		third, same bool
	}{
		{"SUBBI", "ANLI", false, true}, {"ADDI", "ANLI", false, false}, {"SUBBI", "ORLI", false, false}, {"SUBBI", "ANLI", true, false},
	} {
		k := key(37, tc.left, tc.right, tc.third)
		if (k == key(38, tc.left, tc.right, tc.third)) != tc.same || k == key(129, tc.left, tc.right, tc.third) {
			t.Fatal(tc)
		}
	}
}

// Compare actual helper and tail choices across paired literal edits.
// The load can sit between two repeated runs that become calls, even
// when neither neighbouring instruction survives in the caller.
func TestScoreFragmentSearch(t *testing.T) {
	rng := rand.New(rand.NewSource(581))
	hits := 0
	for trial := range 120 {
		var src Asm
		eligible := map[string]bool{}
		var edit int
		for site := range 8 {
			name := fmt.Sprintf("fn%d", site)
			eligible[name] = true
			src.Label(name)
			for range 3 {
				src.Emit("MOVDI", 45, 9)
				src.Emit("INCR", 3)
			}
			src.Emit([]string{"ADDI", "SUBBI", "ANLI"}[rng.Intn(3)], 10)
			src.Emit("MOVRA", 6)
			src.Label(name + ".0")
			switch site {
			case 0, 1:
				edit = len(src.nodes)
				src.Emit("MOVRI", 5, 42)
			default:
				src.Emit("MOVRI", 4, 42)
			}
			switch rng.Intn(4) {
			case 0:
				src.Jump("CJNER", name+".1", 7, 9)
			case 1:
				src.Emit("MOVRI", 3, 8)
			case 2:
				src.Emit("INCR", 4)
			case 3:
				src.Emit("ORLI", 3)
			}
			src.Label(name + ".1")
			for range 2 {
				src.Emit("MOVDI", 52, 10)
				src.Emit("MOVAR", 4)
			}
			src.Emit("RET")
			src.Label("@end." + name)
		}
		a, b := src, src
		b.nodes = slices.Clone(src.nodes)
		b.nodes[edit].args = []int{5, 43}
		ka, oka := a.scoreKey(eligible)
		kb, okb := b.scoreKey(eligible)
		if !oka || !okb {
			t.Fatal("unavailable score")
		}
		if ka != kb {
			continue
		}
		hits++
		for _, asm := range []*Asm{&a, &b} {
			new(searchMemo).outlineCalls(asm, eligible, 2, true)
			foldTails(asm, nil)
		}
		if len(a.nodes) != len(b.nodes) {
			t.Fatalf("trial %d length differs", trial)
		}
		for i, n := range a.nodes {
			m := b.nodes[i]
			if n.op != m.op || n.label != m.label || n.kind != m.kind || n.width() != m.width() {
				t.Fatalf("trial %d node %d differs", trial, i)
			}
		}
	}
	if hits < 20 {
		t.Fatalf("only %d paired scores", hits)
	}
}

func TestScorePhysicalOperands(t *testing.T) {
	var a Asm
	a.Emit("MOVRI", 2, 42)
	a.Emit("MOVRA", 3)
	a.Emit("MOVAD", 2)
	a.Emit("MOVDPTR", 0x103)
	a.Jump("LCALL", "fn")
	a.Label("fn")
	a.Emit("PUSH", 0xd0)
	a.nodes = append(a.nodes, node{op: opINLINE, extra: &nodeExtra{inline: &inlineCode{data: []byte{0x04}}}})
	a.Emit("RETI")
	key, ok := a.scoreKey(map[string]bool{"fn": true})
	if !ok {
		t.Fatal("no key")
	}
	for i, edit := range []func([]node){
		func(ns []node) { ns[0].args = []int{3, 42}; ns[1].args = []int{2} },
		func(ns []node) { ns[0].args = []int{3, 42} },
		func(ns []node) { ns[2].args = []int{10} },
		func(ns []node) { ns[3].args = []int{3} },
		func(ns []node) { ns[4].label = "other" },
		func(ns []node) { ns[4].op = opJMP },
		func(ns []node) { ns[4].caseTest = true },
		func(ns []node) { ns[4].bitTest = true },
		func(ns []node) { ns[4].extra = &nodeExtra{trap: "break"} },
		func(ns []node) { ns[4].extra = &nodeExtra{inline: &inlineCode{}} },
		func(ns []node) { ns[6].args = []int{0xe0} },
		func(ns []node) { ns[7].extra = &nodeExtra{inline: &inlineCode{data: []byte{0x14}}} },
	} {
		b := Asm{nodes: slices.Clone(a.nodes)}
		edit(b.nodes)
		if k, _ := b.scoreKey(map[string]bool{"fn": true}); k == key {
			t.Fatalf("missed physical change %d", i)
		}
	}
}

func TestLiveScores(t *testing.T) {
	key := digest{1}
	b := scoreBook{previous: map[digest]int{key: 20}}
	if b.lookup(key) != 20 {
		t.Fatal("missing saved bound")
	}
	b.record(key, 24)
	if b.lookup(key) != 24 {
		t.Fatal("missing current bound")
	}
	if b.lookup(digest{2}) != 0 {
		t.Fatal("unexpected bound for another candidate")
	}
}

func TestScoreComparisonThreshold(t *testing.T) {
	key := func(value int, left, right opcode, third, forward bool) digest {
		var a Asm
		for i, v := range []int{126, value} {
			target := fmt.Sprint("end", i)
			if i == 0 {
				a.emit(opORLI, 7)
			} else {
				a.emit(left, 7)
			}
			a.emit(opXRLI, 128)
			a.emit(opADDI, v)
			if !forward {
				a.Label(target)
			}
			a.jump(opJNC, target)
			if i == 0 {
				a.emit(opANLI, 5)
			} else {
				a.emit(right, 5)
			}
			if forward {
				a.Label(target)
			}
		}
		if third {
			a.emit(opADDI, 126)
		}
		k, ok := a.scoreKey(nil)
		if !ok {
			t.Fatal("invalid key")
		}
		return k
	}
	for _, tc := range []struct {
		left, right         opcode
		third, forward, hit bool
	}{
		{opANLI, opORLI, false, true, true},
		{opORLI, opORLI, false, true, false},
		{opANLI, opANLI, false, true, false},
		{opANLI, opORLI, true, true, false},
		{opANLI, opORLI, false, false, false},
	} {
		get := func(n int) digest { return key(n, tc.left, tc.right, tc.third, tc.forward) }
		if (get(126) == get(127)) != tc.hit || get(126) == get(129) {
			t.Fatal(tc)
		}
	}
}
