package mcs51

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestIncrementalBoundGraph(t *testing.T) {
	var prior savedSearch
	for step, expr := range []string{"x & 15", "x % 16", "x & 127", "x & 127"} {
		p, err := ir.Parse([]byte(fmt.Sprintf(`
volatile unsigned char input;
unsigned int output;
unsigned int mask(unsigned int x){return %s;}
unsigned int scale(unsigned int x){return x*3;}
void main(void){output=scale(mask(input));}
`, expr)))
		if err != nil {
			t.Fatal(err)
		}
		m := &searchMemo{stats: NewBuildStats()}
		m.facts.previous = map[digest][]byte{}
		for _, r := range prior.Facts {
			m.facts.previous[r.Key] = r.Data
		}
		var facts []*functionFacts
		for _, f := range p.Funcs {
			facts = append(facts, m.factsFor(f))
		}
		got, want := m.analyzeBounds(p, facts), scalarBounds(p)
		if !maps.Equal(got, want) {
			t.Fatalf("step %d: got %v want %v", step, got, want)
		}
		if step > 0 && m.stats.boundHits.Load() == 0 {
			t.Fatal("lost independent summaries")
		}
		if step == 3 && m.stats.boundMisses.Load() != 0 {
			t.Fatal("identical bounds not reused")
		}
		if step < 3 && m.stats.boundMisses.Load() == 0 {
			t.Fatal("changed summary reused")
		}
		saved := savedSearch{Facts: m.facts.save()}
		if !prior.decode(saved.encode(maxEntry)) {
			t.Fatal("bad summary encoding")
		}
	}
}

func TestBoundSourceIdentity(t *testing.T) {
	f := ir.Func{Name: "scale", Temps: []ir.Type{ir.Uint}, Code: []ir.Inst{{Op: ir.OpConst, Value: 500}, {Op: ir.OpRet, X: 0}}}
	a := summarize(f)
	f.Code[0].Line++
	b := summarize(f)
	if a.boundsKey != b.boundsKey || a.key != b.key || a.sources == b.sources {
		t.Fatal("only emitters depend on source references")
	}
	f.Code[0].Value++
	if c := summarize(f); c.boundsKey == b.boundsKey || c.key == b.key {
		t.Fatal("literal edit lost")
	}
}

func TestSummaryTracksSpilledLocals(t *testing.T) {
	p, err := ir.Parse([]byte("volatile unsigned char input; void main(void){unsigned char t=input; input=t+1;}"))
	if err != nil {
		t.Fatal(err)
	}
	q := spillLocals(p)
	if q == nil {
		t.Fatal("no spill candidate")
	}
	m := new(searchMemo)
	facts := m.placementFacts(p, nil)
	x := facts[0]
	if x != m.placementFacts(p, facts)[0] {
		t.Fatal("no reuse")
	}
	if x.key == m.placementFacts(q, facts)[0].key {
		t.Fatal("different local storage reused")
	}
}

func TestIndexedBoundsAcrossPermutations(t *testing.T) {
	// Zero and unknown imports differ. Two call sites contribute to one
	// argument, and the volatile load must never acquire a private bound.
	p, err := ir.Parse([]byte(`
 volatile unsigned char input;
 unsigned int zero, shared, result;
 unsigned int narrow(unsigned int x) { return x & 15u; }
 unsigned int scale(unsigned int x) { return x + zero; }
 void main(void){
  zero=0;
  shared=narrow(input);
  result=scale(shared)+scale(127u);
 }
 `))
	if err != nil {
		t.Fatal(err)
	}
	memo := new(searchMemo)
	var facts []*functionFacts
	for range len(p.Funcs) {
		facts = memo.placementFacts(p, facts)
		got, want := memo.analyzeBounds(p, facts), scalarBounds(p)
		if !maps.Equal(got, want) {
			t.Fatalf("indexed bounds %v, reference %v", got, want)
		}
		if v, ok := got["zero"]; !ok || v != 0 {
			t.Fatalf("missing known zero in %v", got)
		}
		if _, ok := got["input"]; ok {
			t.Fatal("volatile input acquired a bound")
		}
		p.Funcs = append(p.Funcs[1:], p.Funcs[0])
	}
}

func TestMemoVariantSummaries(t *testing.T) {
	m := &searchMemo{survey: true}
	child := &searchMemo{parent: m, schedule: true}
	f := ir.Func{Name: "sample", Code: []ir.Inst{{Op: ir.OpRet, X: -1}}}
	cached := m.placementSummary(f)
	if child.placementSummary(f) != cached {
		t.Fatal("unchanged body missed")
	}
	for _, edit := range []func(*ir.Func){
		func(v *ir.Func) { v.SharedFrame = true },
		func(v *ir.Func) { v.HotDisabled = true },
		func(v *ir.Func) { v.AccessWeight = 2 },
		func(v *ir.Func) { v.Locals = []ir.Global{{Name: "temp", Type: ir.Byte}} },
	} {
		v := f
		edit(&v)
		if got := child.placementSummary(v); got.key != summarize(v).key || got == cached {
			t.Fatal("stale function summary")
		}
		if m.placementSummary(f).key != cached.key {
			t.Fatal("variant changed original")
		}
	}
}

func TestSelectionReplayShiftedSource(t *testing.T) {
	p, err := ir.Parse([]byte("volatile unsigned char x; void main(void){ x++; }"))
	if err != nil {
		t.Fatal(err)
	}
	f := p.Funcs[0]
	m := &searchMemo{stats: NewBuildStats()}
	first := m.selection(f, nil, nil)
	m.facts.previous = map[digest][]byte{}
	m.plans.Range(func(k, v any) bool {
		bits := make([]byte, (len(f.Code)+7)/8)
		for pc := range first.at {
			bits[pc/8] |= 1 << (pc % 8)
		}
		m.facts.previous[k.(planKey).windows] = bits
		return true
	})
	f.Code = slices.Clone(f.Code)
	for i := range f.Code {
		f.Code[i].Line += 100
	}
	second := m.selection(f, nil, nil)
	if second.frames == first.frames || m.stats.matchHits.Load() != 1 || len(second.at) != len(first.at) {
		t.Fatal("shifted instructions should replay windows with new emitters")
	}
}

func TestClosedSelectionWindow(t *testing.T) {
	// A call can consume more arguments than the short-window scratch space.
	var code []ir.Inst
	call := ir.Inst{Op: ir.OpCall, Dst: 1024}
	for i := range 18 {
		id := 3*i + 1
		code = append(code, ir.Inst{Op: ir.OpConst, Dst: id})
		call.Args = append(call.Args, id)
	}
	code = append(code, call, ir.Inst{Op: ir.OpRet, X: 1024})
	if !closed(code) || closed(code[1:]) || closed(code[:len(code)-1]) {
		t.Fatal("window must define and consume each temporary locally")
	}
	call.Args[0] = call.Args[1]
	if closed(code) {
		t.Fatal("duplicated use")
	}
}
