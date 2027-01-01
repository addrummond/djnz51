package mcs51

import (
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestRegisterKey(t *testing.T) {
	p := &ir.Program{Funcs: []ir.Func{{Name: "f", Ret: ir.Byte}}}
	m := Map{FrameBase: map[string]int{"f": 48}}
	m.Placement.DirectEnd = 8
	slots := map[string]frame{"f": {helperRoom: true}}
	key := func(x, y int, suffix func(*Asm)) digest {
		t.Helper()
		var a Asm
		a.Label("f")
		a.Line(x)
		a.emit(opADDI, x)
		a.emit(opMOVDI, 52, x)
		a.emit(opMOVDI, 53, y)
		if suffix != nil {
			suffix(&a)
		}
		a.emit(opRET)
		k, _, ok := a.registerKey(p, m, slots, nil, false, nil, &registerContext{})
		if !ok {
			t.Fatal("unexpectedly ineligible")
		}
		return k
	}
	base := key(42, 42, nil)
	if base != key(43, 43, nil) {
		t.Fatal("renaming a repeated literal or changing a line broke reuse")
	}
	if base == key(42, 43, nil) {
		t.Fatal("copy reuse can observe equal values across different destinations")
	}
	for _, v := range []int{0, 1, 255, 0x81} {
		if base == key(v, v, nil) {
			t.Errorf("lost special operand %d", v)
		}
	}
	for i, suffix := range []func(*Asm){
		func(a *Asm) { a.emit(opMOVAI, 42) },
		func(a *Asm) { a.emit(opMOVRI, 3, 42) },
		func(a *Asm) { a.emit(opMOVDI, 3, 42) },
		func(a *Asm) { a.emit(opADDCI, 42) },
	} {
		if key(42, 42, suffix) == key(43, 43, suffix) {
			t.Errorf("suffix %d: folding can expose a match", i)
		}
	}
	check := func(what string) {
		t.Helper()
		if base == key(42, 42, nil) {
			t.Errorf("missing dependency on %s", what)
		}
	}
	m.Placement.DirectEnd++
	check("safe frames")
	m.Placement.DirectEnd--
	slots["f"] = frame{}
	check("helper eligibility")
	slots["f"] = frame{helperRoom: true}
	p.Funcs[0].Ret = ir.Void
	check("return registers")
	p.Funcs[0].Ret = ir.Byte
	m.Interrupts = []Interrupt{{Handler: "f"}}
	check("interrupt saves")
}

func TestRegisterProbeLimits(t *testing.T) {
	m := &searchMemo{stats: NewBuildStats()}
	k := digest{17}
	m.scores.previous = map[digest]int{stackBoundKey(k): 120}
	for _, limit := range []int{0, 121, 120, 119} {
		p, err := m.reuseProbe(k, limit, true, nil)
		if p != nil || (err == errNoGain) != (limit == 119 || limit == 120) {
			t.Fatalf("limit %d gave %v, %v", limit, p, err)
		}
	}
	m.scores.previous[k] = 121<<1 | 1
	for range 2 {
		p, err := m.reuseProbe(k, 0, true, nil)
		if err != nil || p == nil || p.size != 121 || !p.overflow {
			t.Fatalf("exact score %v, %v", p, err)
		}
	}
	if m.stats.registerReuse.previous.Load() != 4 || m.stats.registerReuse.local.Load() != 1 || m.stats.scoreReuse.previous.Load() != 0 {
		t.Fatal("incorrect attribution of bound, exact or promoted hits")
	}
}

func TestInlineRegisterKey(t *testing.T) {
	p := &ir.Program{Funcs: []ir.Func{{Name: "f", Params: []ir.Type{ir.Byte}, Ret: ir.Byte}}}
	m := Map{FrameBase: map[string]int{"f": 48}, Stack: 12, HelperStack: 6}
	slots := map[string]frame{"f": {params: []int{5}}}
	key := func(add, store int, skip bool) digest {
		t.Helper()
		var a Asm
		a.Label("f")
		a.emit(opMOVDI, 48, store)
		a.emit(opADDI, add)
		a.emit(opRET)
		k, pins, ok := a.registerKey(p, m, slots, nil, true, borrowedParams{"f": {skip}}, &registerContext{})
		if !ok || !pins.has(1) || pins.has(44) {
			t.Fatal("unexpected immediate restrictions")
		}
		return k
	}
	base := key(42, 44, false)
	if base != key(43, 44, false) || base == key(1, 44, false) || base == key(42, 45, false) || base == key(42, 44, true) {
		t.Fatal("promoted trials must preserve special additions, literal stores and borrowed inputs")
	}
	slots["f"].params[0]++
	if base == key(42, 44, false) {
		t.Fatal("ignored parameter placement")
	}
	slots["f"].params[0]--
	m.Stack++
	if base == key(42, 44, false) {
		t.Fatal("ignored available stack")
	}
	// Forwarding a promoted store can create a match with another ADD.
	var a Asm
	a.emit(opMOVRA, 3)
	a.emit(opMOVAI, 44)
	a.emit(opADDR, 3)
	a.emit(opRET)
	forwardRegisters(&a)
	if !a.forwardedAdds.has(44) {
		t.Fatal("missing synthesized ADD dependency")
	}
}

func TestInlinePriceAndBound(t *testing.T) {
	p, err := ir.Parse([]byte(`volatile unsigned char x,y;
    unsigned char inc(unsigned char v) {return v+1;}
    void main(void) { y=inc(x); x=inc(y); }`))
	if err != nil {
		t.Fatal(err)
	}
	for _, trial := range []bool{false, true} {
		m := &searchMemo{stats: NewBuildStats(), listing: true, slots: make(chan struct{}, 2)}
		m.scores.previous = map[digest]int{}
		emit := func(limit int, price bool) (Output, error) {
			return m.emitTrial(p, trial, nil, nil, false, nil, 2*outlinePasses, true, limit, bankPlan{}, price)
		}
		full, err := emit(0, false)
		if err != nil {
			t.Fatal(err)
		}
		cost, err := emit(full.size()+1, true)
		if err != nil || cost.probe == nil || cost.Image != nil || cost.Listing != "" || compareImages(cost, full) != 0 {
			t.Fatalf("trial %v price %d, full %d: %v", trial, cost.size(), full.size(), err)
		}
		linked, err := cost.probe.rebuild()
		if err != nil {
			t.Fatal(err)
		}
		compareArtifacts(t, linked, full)
		before := m.stats.registers.calls.Load()
		if _, err := emit(full.size(), true); err != errNoGain || m.stats.registers.calls.Load() != before {
			t.Fatalf("failed to reject a tie before promotion: %v", err)
		}
		if out, err := emit(full.size()+1, true); err != nil || compareImages(out, full) != 0 || m.stats.registers.calls.Load() == before {
			t.Fatalf("loss suppressed a potential winner: %v", err)
		}
	}
}
