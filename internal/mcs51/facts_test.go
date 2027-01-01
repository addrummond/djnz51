package mcs51

import (
	"bytes"
	"fmt"
	"maps"
	"reflect"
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
		if step > 0 && m.stats.boundReuse.previous.Load() == 0 {
			t.Fatal("lost independent summaries")
		}
		if step == 3 && m.stats.boundMisses.Load() != 0 {
			t.Fatal("identical bounds not reused")
		}
		if step < 3 && m.stats.boundMisses.Load() == 0 {
			t.Fatal("changed summary reused")
		}
		previous := m.stats.boundReuse.previous.Load()
		m.analyzeBounds(p, facts)
		if m.stats.boundReuse.local.Load() == 0 || m.stats.boundReuse.previous.Load() != previous {
			t.Fatal("repeated analysis should use local summaries")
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
	if second.frames == first.frames || m.stats.selectionReuse.previous.Load() != 1 || len(second.at) != len(first.at) {
		t.Fatal("shifted instructions should replay windows with new emitters")
	}
	m.selection(f, nil, nil)
	if m.stats.selectionReuse.local.Load() != 1 || m.stats.selectionReuse.previous.Load() != 1 {
		t.Fatal("repeated selection should use the local plan")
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

// Every field used by the previous typed JSON fingerprint must still
// distinguish instructions. Adding a field should force a key audit.
func TestSelectionInstructionFields(t *testing.T) {
	base := ir.Inst{Op: ir.OpConst}
	before := appendSelectionInst(nil, &base)
	typ := reflect.TypeOf(base)
	for j := range typ.NumField() {
		field := typ.Field(j)
		if !field.IsExported() || field.Tag.Get("json") == "-" {
			continue
		}
		v := base
		f := reflect.ValueOf(&v).Elem().Field(j)
		switch f.Kind() {
		case reflect.Pointer:
			f.Set(reflect.New(f.Type().Elem()))
		case reflect.Slice:
			f.Set(reflect.MakeSlice(f.Type(), 1, 1))
		case reflect.String:
			f.SetString("x")
		case reflect.Int:
			f.SetInt(-1)
		case reflect.Uint8, reflect.Uint64:
			f.SetUint(2)
		case reflect.Bool:
			f.SetBool(true)
		default:
			t.Fatalf("unrecognized instruction field %s", field.Name)
		}
		if bytes.Equal(before, appendSelectionInst(nil, &v)) != (field.Name == "Line") {
			t.Errorf("wrong key dependency on %s", field.Name)
		}
	}
	v := ir.Inst{Op: ir.OpCall, Name: "f", Args: []int{42}, Bases: []string{"array"}}
	key := appendSelectionInst(nil, &v)
	v.Line++
	if !bytes.Equal(key, appendSelectionInst(nil, &v)) {
		t.Error("source number included in fallback")
	}
	v.Args[0]++
	if bytes.Equal(key, appendSelectionInst(nil, &v)) {
		t.Error("argument lost in fallback")
	}
}

func longKeyInput(n int) ir.Func {
	f := ir.Func{Name: "caller", Temps: make([]ir.Type, n), Code: make([]ir.Inst, n)}
	for j := range n {
		f.Temps[j] = ir.Byte
		f.Code[j] = ir.Inst{Op: ir.OpLoad, Name: "sample", Origin: "inlined", Line: j + 1, Dst: j}
	}
	return f
}

func TestFunctionFingerprintBlocks(t *testing.T) {
	f := longKeyInput(4096)
	var initial, next functionFacts
	initial.fingerprint(f)
	for _, i := range []int{0, len(f.Code) / 2, len(f.Code) - 1} {
		ins := &f.Code[i]
		old := *ins
		ins.Line++
		next.fingerprint(f)
		if initial.key != next.key || initial.boundsKey != next.boundsKey || initial.sources == next.sources {
			t.Fatalf("source ID at %d", i)
		}
		*ins = old
		ins.Name = "output"
		next.fingerprint(f)
		if initial.key == next.key || initial.boundsKey == next.boundsKey || initial.sources != next.sources {
			t.Fatalf("load at %d", i)
		}
		*ins = old
	}
}

func BenchmarkFunctionFingerprints(b *testing.B) {
	for _, n := range []int{32, 2048, 16384} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			f := longKeyInput(n)
			var x functionFacts
			b.ReportAllocs()
			for b.Loop() {
				x.fingerprint(f)
			}
		})
	}
}

func TestInlinePlacementSummary(t *testing.T) {
	f := ir.Func{Name: "leaf", Code: []ir.Inst{{Op: ir.OpRet, X: -1}}}
	m := new(searchMemo)
	m.prepareRoots(&ir.Program{Funcs: []ir.Func{f}})
	if m.placementSummary(f) != m.roots[&f.Code[0]] {
		t.Fatal("missed original body")
	}
	f.Code = slices.Clone(f.Code)
	hit := m.placementSummary(f)
	if m.placementSummary(f) != hit {
		t.Fatal("missed shared expansion")
	}
	f.AccessWeight++
	if m.placementSummary(f) == hit {
		t.Fatal("reused incompatible expansion")
	}
	m.roots = nil
	f.Code[0].Line = 33
	if m.placementSummary(f).sources != summarize(f).sources {
		t.Fatal("reused mutable body outside search")
	}
}
