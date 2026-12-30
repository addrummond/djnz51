package mcs51

import (
	"fmt"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func pressureFunction(name string, bytes int, children ...string) ir.Func {
	f := ir.Func{Name: name, Ret: ir.Void}
	for j := 0; j < bytes; j++ {
		f.Locals = append(f.Locals, ir.Global{Name: fmt.Sprintf("%s%d", name, j), Type: ir.Byte, Volatile: true})
	}
	for _, child := range children {
		f.Code = append(f.Code, ir.Inst{Op: ir.OpCall, Name: child, Dst: -1})
	}
	f.Code = append(f.Code, ir.Inst{Op: ir.OpRet, X: -1, Dst: -1})
	return f
}

func TestIncrementalPressure(t *testing.T) {
	p := &ir.Program{Funcs: []ir.Func{
		pressureFunction("main", 25, "a", "other"), pressureFunction("a", 96), pressureFunction("other", 4),
	}}
	m := &searchMemo{stats: NewBuildStats()}
	run := func(wantSkip bool) {
		t.Helper()
		before := m.stats.pressureSkips.Load()
		got, _, _, err := m.layoutSearch(p, nil, false, 0, nil, p)
		want, _, _, ref := layout(p, nil)
		if err != ref || got.RAM != want.RAM || (m.stats.pressureSkips.Load() > before) != wantSkip {
			t.Fatalf("RAM %d/%d, error %v/%v, expected skip %v, count %d", got.RAM, want.RAM, err, ref, wantSkip, m.stats.pressureSkips.Load())
		}
	}
	run(false)
	p.Funcs[2] = pressureFunction("other", 12)
	run(true)
	p.Funcs[1] = pressureFunction("a", 50)
	run(false)
	p.Funcs[1] = pressureFunction("a", 96)
	p.Funcs[0] = pressureFunction("main", 25, "other")
	p.Funcs[2] = pressureFunction("other", 12, "a")
	run(false)
}

func TestPressurePriority(t *testing.T) {
	p := &ir.Program{Funcs: []ir.Func{pressureFunction("main", 70), pressureFunction("irq", 27), pressureFunction("fast", 27)},
		Interrupts: map[int]string{0: "irq", 1: "fast"}, IRQPriorities: map[int]int{1: 1}}
	m := new(searchMemo)
	m.pressure.Store(pressureKey(p), pressurePaths{{"main"}, {"irq"}, {"fast"}, {"irq"}})
	facts := m.placementFacts(p, nil)
	if !m.exceedsDirect(p, facts, nil, nil, nil, 0) {
		t.Fatal("nested handlers did not consume separate frames")
	}
	p.IRQPriorities[1] = 0
	if m.exceedsDirect(p, facts, nil, nil, nil, 0) {
		t.Fatal("equal priority frames should overlap")
	}
	if !m.exceedsDirect(p, facts, nil, nil, nil, 24) {
		t.Fatal("required DATA omitted")
	}
	delete(p.Interrupts, 1)
	delete(p.Interrupts, 0)
	if m.exceedsDirect(p, facts, nil, nil, nil, 24) {
		t.Fatal("counted removed handlers")
	}
}
