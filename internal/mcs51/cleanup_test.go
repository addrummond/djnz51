package mcs51

import (
	"reflect"
	"slices"
	"testing"
)

// Keep the interrupt jump over the worker, and both growing and shrinking
// rewrites outside it. Only the worker is eligible for reuse.
func cleanupFixture(line int, live byte) Asm {
	a := Asm{multi: true}
	a.jump(opLJMP, "irq")
	a.Label("first")
	a.emit(opSUBB, acc)
	a.emit(opANLI, 2)
	a.emit(opCLR)
	for range 500 {
		a.emit(opNOP)
	}
	a.emit(opRET)
	a.Label("@end.first")
	a.Label("worker")
	a.Line(line)
	a.sourceLabel("worker.0")
	a.emit(opMOVRI, 2, 42)
	a.emit(opMOVAR, 2)
	a.jump(opLCALL, "last")
	a.nodes[len(a.nodes)-1].callLive = live
	for range 12 {
		a.emit(opNOP)
	}
	a.jump(opJNZ, "worker.0")
	a.emit(opRET)
	a.Label("@end.worker")
	a.Label("last")
	a.emit(opMOVRA, 2)
	a.emit(opMOVAI, 17)
	a.emit(opADDR, 2)
	a.emit(opRET)
	a.Label("@end.last")
	a.Label("irq")
	a.jump(opLCALL, "worker")
	a.emit(opRETI)
	return a
}

func checkCleanup(t *testing.T, m *searchMemo, a Asm, forward bool) []node {
	t.Helper()
	want := a
	want.nodes = slices.Clone(a.nodes)
	want.refs = bindRegisterLabels(want.nodes)
	a.refs = bindRegisterLabels(a.nodes)
	want.cleanRegisters(nil, forward)
	a.cleanRegisters(m, forward)
	if !reflect.DeepEqual(want.nodes, a.nodes) || a.forwardedAdds != want.forwardedAdds {
		t.Fatalf("cached cleanup differs from full sweeps (%d and %d nodes)", len(a.nodes), len(want.nodes))
	}
	return a.nodes
}

func TestCleanupReuse(t *testing.T) {
	for _, forward := range []bool{true, false} {
		m := &searchMemo{stats: new(BuildStats)}
		checkCleanup(t, m, cleanupFixture(1, 4), forward)
		if m.stats.cleanupHits.Load() != 0 {
			t.Fatal("first visit hit cache")
		}
		nodes := checkCleanup(t, m, cleanupFixture(13, 4), forward)
		if m.stats.cleanupHits.Load() == 0 || !slices.ContainsFunc(nodes, func(n node) bool { return n.op == opMOVRI && n.line == 13 }) {
			t.Fatal("stable body should retain the new source line and live register")
		}
		if !slices.ContainsFunc(nodes, func(n node) bool { return n.op == opRLC }) || !slices.ContainsFunc(nodes, func(n node) bool { return n.op == opADDI && n.args[0] == 17 }) {
			t.Fatal("adjacent carry-mask or forwarded addition missing")
		}
		hits := m.stats.cleanupHits.Load()
		nodes = checkCleanup(t, m, cleanupFixture(17, 0), forward)
		if m.stats.cleanupHits.Load() != hits || !slices.ContainsFunc(nodes, func(n node) bool { return n.op == opMOVAI && n.args[0] == 42 }) {
			t.Fatal("changed call liveness must enable forwarding")
		}
	}
}

func TestCleanupBoundaries(t *testing.T) {
	for name, edit := range map[string]func(*Asm){
		"incoming": func(a *Asm) { a.jump(opJNZ, "worker.0") },
		"outgoing": func(a *Asm) {
			for i := range a.nodes {
				if a.nodes[i].op == opJNZ {
					a.nodes[i].label = "last"
				}
			}
		},
		"call inside": func(a *Asm) { a.jump(opLCALL, "worker.0") },
		"fallthrough": func(a *Asm) {
			for i := range a.nodes {
				if a.nodes[i].op == opRET {
					a.nodes[i].op = opNOP
					break
				}
			}
		},
		"PSW":              func(a *Asm) { a.emit(opMOVAD, 0xd0) },
		"raw displacement": func(a *Asm) { a.emit(opCJNE, 1, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			m := &searchMemo{stats: new(BuildStats)}
			a := cleanupFixture(1, 4)
			edit(&a)
			checkCleanup(t, m, a, true)
			if m.stats.cleanupChecks.Load() != 0 {
				t.Fatal("expected whole-program cleanup")
			}
		})
	}
}

func TestCleanupSameLength(t *testing.T) {
	m := &searchMemo{stats: new(BuildStats)}
	for range 2 {
		a := cleanupFixture(1, 4)
		for i := range a.nodes {
			if a.nodes[i].op == opLCALL {
				a.nodes[i+1] = node{op: opADDI, args: []int{1}}
				a.nodes[i+2] = node{op: opCLR}
				break
			}
		}
		nodes := checkCleanup(t, m, a, false)
		if !slices.ContainsFunc(nodes, func(n node) bool { return n.op == opINCA }) || m.stats.cleanupHits.Load() != 0 {
			t.Fatal("a length-preserving change is not a stable sweep")
		}
	}
}

func TestCleanupDependencies(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Asm, int, bool)
	}{
		{"branch destination", func(a *Asm, _ int, changed bool) {
			branch := slices.IndexFunc(a.nodes, func(n node) bool { return n.op == opJNZ })
			a.nodes[branch-1] = a.nodes[branch]
			a.nodes[branch] = node{kind: labelNode, label: "exit"}
			if changed {
				a.nodes[branch-1].label = "exit"
			}
		}},
		{"inline assembly input", func(a *Asm, call int, changed bool) {
			code := &inlineCode{}
			if !changed {
				code.reads.include(2)
			}
			a.nodes[call] = node{op: opINLINE, extra: &nodeExtra{inline: code}}
		}},
		{"DPTR reuse", func(a *Asm, call int, changed bool) {
			a.extended = changed
			for _, j := range []int{call + 1, call + 2} {
				a.nodes[j] = node{op: opMOVDPTR, args: []int{0x1234}}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &searchMemo{stats: new(BuildStats)}
			for trial := range 3 {
				a := cleanupFixture(1, 4)
				i := slices.IndexFunc(a.nodes, func(n node) bool { return n.op == opLCALL })
				tc.edit(&a, i, trial == 2)
				checkCleanup(t, m, a, true)
				if trial == 1 && m.stats.cleanupHits.Load() == 0 {
					t.Fatal("missing reuse on identical inputs")
				}
				if trial == 1 {
					m.stats.cleanupHits.Store(0)
				}
				if trial == 2 && m.stats.cleanupHits.Load() != 0 {
					t.Fatal("reused a changed dependency")
				}
			}
		})
	}
}

// Other trials may bind different reference numbers to the same branches.
// Keep distinct sources even for identical local instruction sequences.
func TestCleanupAdjacentFunctions(t *testing.T) {
	m := &searchMemo{stats: new(BuildStats)}
	for trial := range 2 {
		a := Asm{multi: true}
		if trial == 1 {
			a.jump(opLCALL, "last")
		}
		a.Label("start")
		a.jump(opLCALL, "first")
		a.emit(opRET)
		a.Label("@end.start")
		for _, name := range []string{"first", "second", "third"} {
			a.Label(name)
			a.Line(len(name) + trial)
			a.sourceLabel(name + ".loop")
			for range 175 {
				a.emit(opNOP)
			}
			a.jump(opMOVDPTR, "table")
			a.jump(opLCALL, "last")
			a.jump(opJNZ, name+".loop")
			a.emit(opRET)
			a.Label("@end." + name)
		}
		a.Label("last")
		a.emit(opRET)
		a.Label("@end.last")
		a.Label("table")
		a.emit(opDB, 33)
		checkCleanup(t, m, a, true)
	}
	if n := m.stats.cleanupHits.Load(); n < 500 || n*2 != m.stats.cleanupChecks.Load() {
		t.Fatalf("expected hits on all three functions, got %d reused nodes", n)
	}
}
