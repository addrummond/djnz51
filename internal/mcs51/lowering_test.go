package mcs51

import (
	"reflect"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestLoweredBindings(t *testing.T) {
	p, err := ir.Parse([]byte(`volatile unsigned char x, y;
    unsigned char inc(unsigned char v) {return v+1;}
    void main(void) { y=inc(x); }`))
	if err != nil {
		t.Fatal(err)
	}
	m := &searchMemo{stats: NewBuildStats()}
	facts := make([]*functionFacts, len(p.Funcs))
	layout, frames, plans, err := m.placeCandidate(p, nil, false, 0, nil, &overlayPlanner{original: p}, facts)
	if err != nil {
		t.Fatal(err)
	}
	for j, f := range p.Funcs {
		if f.Name != "main" {
			continue
		}
		run := func(borrowed borrowedParams, hit bool) {
			t.Helper()
			var got, want Asm
			n := m.stats.loweringHits.Load()
			d := lowerFunction(&got, f, layout, layout.Data, frames, plans[f.Name], nil, borrowed, facts[j])
			fresh := lower(&want, f, layout, layout.Data, frames, plans[f.Name], nil, borrowed)
			shortenRegisters(want.nodes)
			if fresh != d || !reflect.DeepEqual(got.nodes, want.nodes) || (m.stats.loweringHits.Load() != n) != hit {
				t.Fatalf("expected reuse %v, hits %d, nodes equal %v", hit, m.stats.loweringHits.Load()-n, reflect.DeepEqual(got.nodes, want.nodes))
			}
			forwardRegisters(&got)
		}
		run(nil, false)
		run(nil, true)
		run(borrowedParams{"inc": {true}}, false)
		x := layout.Locations["x"]
		layout.Locations["x"] = layout.Locations["y"]
		run(nil, false)
		layout.Locations["x"] = x
		run(nil, true)
		return
	}
	t.Fatal("missing main")
}

func TestForwardingKeepsSharedOperands(t *testing.T) {
	for _, op := range []opcode{opMOVRD, opMOVRI} {
		var a Asm
		a.emit(op, 3, 42)
		a.emit(opMOVDR, 23, 3)
		a.emit(op, 3, 42)
		first, next := a.nodes[0], a.nodes[1]
		args := a.nodes[2].args
		if !foldRegisterMove(&first, &next, 0) || args[0] != 3 || first.args[0] != 23 {
			t.Fatal("register forwarding modified a shared operand")
		}
	}
}
