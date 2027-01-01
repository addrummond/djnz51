package mcs51

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestInlineBranches(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned char x;
 void empty(void){}
 unsigned char twice(unsigned char v){return v+v;}
 void step(void){
    if(x==0){return;}
    while(x>3){x=x-3;}
    x=twice(x);
 }
 void wrap(void){step();}
 void main(void){
    while(1){
       if(command == 3){while(1){}}
       x=sample;
       empty();
       if(x!=8){wrap();}
       response=x;
    }
 }
 `
	parse := func() *ir.Program {
		t.Helper()
		p, err := ir.Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := parse()
	cache := make(spliceCache)
	inlineWith(p, cache, true)
	if len(cache) == 0 {
		t.Fatal("expected reusable splices")
	}
	for _, name := range []string{"", "empty", "step", "wrap"} {
		got, gotPC := inlineWith(p, cache, false, name)
		want, wantPC := inlineExcept(p, name)
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(gotPC, wantPC) {
			t.Fatalf("changed splice or source labels retaining %q", name)
		}
	}
	q, pcs := inlineOnce(p)
	if !reflect.DeepEqual(p, parse()) {
		t.Fatal("modified input")
	}
	if err := q.Verify(); err != nil {
		t.Fatal(err)
	}
	if len(q.Funcs) != 2 || q.Funcs[0].Name != "twice" || q.Funcs[1].Name != "main" {
		t.Fatalf("unexpected functions %+v", q.Funcs)
	}
	old, now := p.Funcs[len(p.Funcs)-1], q.Funcs[1]
	if len(pcs) != len(old.Code) {
		t.Fatalf("main PC remapping %v", pcs)
	}
	for pc, i := range old.Code {
		if i.Op == ir.OpCall {
			continue
		}
		if i.Op == ir.OpJmp || i.Op == ir.OpJz {
			i.Target = pcs[i.Target]
		}
		if !reflect.DeepEqual(now.Code[pcs[pc]], i) {
			t.Fatalf("bad remapping at %d: %v", pc, pcs)
		}
	}
	out, err := compilePlaced(p, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.Map.Frames["step"]; ok {
		t.Fatal("expected smaller inlined variant")
	}
	runStorage(t, src, out, []byte{0, 1, 2, 3, 4, 8, 11, 255}, []byte{0, 2, 4, 6, 2, 8, 4, 6})
}

func TestInlineBoundaries(t *testing.T) {
	p, err := ir.ParseUnits([]ir.Unit{
		{Name: "a.c", Source: []byte(`
    unsigned char g;
    void shared(void){++g;}
    void foreign(void);
    void arg(unsigned char a){g=a;}
    unsigned char value(void){return g;}
    void main(void){shared();shared();foreign();arg(value());}
    `)},
		{Name: "b.c", Source: []byte("extern unsigned char g; void foreign(void){g=42;}")},
	})
	if err != nil {
		t.Fatal(err)
	}
	q, pcs := inlineOnce(p)
	if q == p || pcs == nil || len(q.Funcs) != 4 {
		t.Fatal("expected only foreign to inline")
	}
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, present := out.Map.Code["foreign"]; present || !strings.Contains(out.Listing, `inlined from "b.c"`) {
		t.Fatal(out.Listing)
	}
	for _, name := range []string{"shared", "arg", "value"} {
		if _, ok := out.Map.Code[name]; !ok {
			t.Errorf("missing %s", name)
		}
	}
}

func TestInlineParameterLifetime(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned char x;
 void update(void){while(x>7){x=x-7;}}
 unsigned char combine(unsigned char v){
    x=v;
    update();
    return x+v;
 }
 void main(void){
    while(1){
       if(command==3){while(1){}}
       response=combine(sample);
    }
 }
 `
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	q, pcs := inlineOnce(p)
	if len(q.Funcs) != 2 || pcs != nil {
		t.Fatalf("expected only combine to change, got %d funcs and PCs %v", len(q.Funcs), pcs)
	}
	out, err := compilePlaced(q, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 7, 9, 15, 255}, []byte{0, 2, 14, 11, 16, 2})
}

// Branches on both sides of a splice must follow the same instructions
// whether the worker owns the caller or starts from a shared version.
func TestPrivateSplices(t *testing.T) {
	const src = `
    volatile unsigned char v;
    void first(){ v=1; }
    void second(){ if(v)return; v=2; }
    void empty(){}
    void third(){ if(v)v=3;else v=4; }
    void last(){ v=5; }
    void main(){
        do {
            first();
            if(v){second();empty();}
            third();
            last();
        } while(v);
    }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	shared := make(spliceCache)
	inlineWith(p, shared, true)
	for _, keep := range []string{"first", "second", "empty", "third", "last", ""} {
		// Recording retains immutable versions of the caller, so each
		// splice uses fresh storage even after a cache miss.
		want, pcs := inlineWith(p, make(spliceCache), true, keep)
		if want == p {
			t.Fatal("no inlining")
		}
		for _, cache := range []spliceCache{shared, nil} {
			got, mapping := inlineWith(p, cache, false, keep)
			if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(mapping, pcs) {
				t.Fatalf("different inline result keeping %q", keep)
			}
		}
	}
}

// A forwarded volatile read must survive branches introduced by setup.
// The original main PC should land at the reload for the restored page.
func TestForwardingAcrossLateInline(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response, page;
	static inline unsigned char plus(unsigned char x){return x+1;}
	void setup(void){if(sample)page=2;}
	void main(void){
		while(1){
			if(command==3){while(1){}}
			page=sample;
			unsigned char saved=page;
			page=plus(saved);
			setup();
			page=saved;
			response=page;
		}
	}`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	q := p.InlineValues()
	if q == p || len(q.Funcs) != 2 {
		t.Fatal("expected only the value helper to inline")
	}
	cache := make(spliceCache)
	r, pcs := inlineWith(q, cache, true)
	if len(r.Funcs) != 1 || len(r.Funcs[0].Locals) != 1 || !strings.HasPrefix(r.Funcs[0].Locals[0].Name, "@spill.") {
		t.Fatal("expected setup to inline and the saved page to spill")
	}
	again, remap := inlineWith(q, cache, false)
	if !reflect.DeepEqual(r, again) || !reflect.DeepEqual(pcs, remap) {
		t.Fatal("cached repair changed result")
	}
	main := q.Funcs[len(q.Funcs)-1]
	if len(main.Locals) != 0 {
		t.Fatal("expected saved page to forward across setup")
	}
	for pc, i := range main.Code {
		if i.Op == ir.OpCall && i.Name == "setup" {
			got := r.Funcs[0].Code[pcs[pc+1]]
			if got.Op != ir.OpLoad || got.Name != r.Funcs[0].Locals[0].Name {
				t.Fatalf("remap: %+v", got)
			}
		}
	}
	out, err := compileProgram(r, false)
	if err != nil {
		t.Fatal(err)
	}
	input := []byte{0, 1, 127, 255}
	runStorage(t, src, out, input, input)
}

func TestForwardAcrossPulse(t *testing.T) {
	const src = `
	volatile unsigned char input, output, control;
	static inline unsigned char next(unsigned char v){return v+1;}
	void pulse(void){control=1;control=0;}
	void main(void){
		unsigned char a[2];
		a[0]=next(input); a[1]=input;
		pulse();
		output=a[0]; output=a[1];
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Image) > 32 {
		t.Fatalf("expected register-only pulse, got %d bytes\n%s", len(out.Image), out.Listing)
	}
}

func TestRepairAssemblyOutputs(t *testing.T) {
	const src = `
	volatile unsigned char command,sample,response,control;
	static inline unsigned char next(unsigned char v){return v+1;}
	void pulse(void){if(sample)control=1;control=0;}
	void main(void){
		while(1){
			if(command==3){while(1){}}
			unsigned char a=next(sample),b=19;
			__asm__ volatile("MUL AB" : "+a"(a), "+b"(b));
			pulse();
			response=a^b;
		}
	}`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	q := p.InlineValues()
	r, _ := inlineOnce(q)
	if len(r.Funcs) != 1 || len(r.Funcs[0].Locals) != 2 {
		t.Fatal("expected two simultaneous spills")
	}
	for _, v := range r.Funcs[0].Locals {
		if !strings.HasPrefix(v.Name, "@spill.") {
			t.Fatalf("unexpected local %s", v.Name)
		}
	}
	out, err := compileProgram(r, false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for i := range 256 {
		x := uint16(byte(i+1)) * 19
		inputs = append(inputs, byte(i))
		want = append(want, byte(x)^byte(x>>8))
	}
	runStorage(t, src, out, inputs, want)
}

func TestInlineMovedCaller(t *testing.T) {
	p, err := ir.Parse([]byte(`
	volatile unsigned char v;
	void leaf(){v=1;}
	void inner(){leaf();v=2;}
	void outer(){inner();v=3;}
	void main(){outer();v=4;}`))
	if err != nil {
		t.Fatal(err)
	}
	// Merge inner into outer and then outer into main before visiting leaf.
	byName := map[string]ir.Func{}
	for _, f := range p.Funcs {
		byName[f.Name] = f
	}
	p.Funcs = []ir.Func{byName["inner"], byName["outer"], byName["leaf"], byName["main"]}
	q, pcs := inlineOnce(p)
	if len(q.Funcs) != 1 || q.Funcs[0].Name != "main" || len(pcs) != len(byName["main"].Code) {
		t.Fatal("nested splice lost the caller or main PC mapping")
	}
	var values []uint64
	for _, i := range q.Funcs[0].Code {
		if i.Op == ir.OpConst {
			values = append(values, i.Value)
		}
	}
	if !reflect.DeepEqual(values, []uint64{1, 2, 3, 4}) {
		t.Fatalf("inlined constants: %v", values)
	}
}

func TestSpliceSiblingsInDefinitionOrder(t *testing.T) {
	p, err := ir.Parse([]byte(`
 volatile unsigned char x;
 void a(void){ unsigned char t=x; if(t) return; x=t+1; }
 void b(void){}
 void c(void){ unsigned char t=x; if(!t) x=t+2; }
 void main(void){ do { c(); if(x) b(); a(); } while (x); }
 `))
	if err != nil {
		t.Fatal(err)
	}
	var caller ir.Func
	var group []int
	for i, f := range p.Funcs {
		if f.Name == "main" {
			caller = f
		} else {
			p.Funcs[i].File = "helper.c"
			group = append(group, i)
		}
	}
	if len(group) != 3 {
		t.Fatalf("got %d helpers", len(group))
	}
	for range len(group) {
		want := caller
		pcs := make([]int, len(want.Code))
		for i := range pcs {
			pcs[i] = i
		}
		for _, idx := range group {
			callee := p.Funcs[idx]
			at := slices.IndexFunc(want.Code, func(i ir.Inst) bool { return i.Op == ir.OpCall && i.Name == callee.Name })
			old := len(want.Code)
			want = spliceVoid(want, at, callee, false)
			for j, v := range pcs {
				if v > at {
					pcs[j] += len(want.Code) - old
				}
			}
		}
		got, mapping := spliceSiblings(caller, p.Funcs, group)
		if !reflect.DeepEqual(got, want) || !slices.Equal(mapping, pcs) {
			t.Fatalf("batch differs from sequential expansion for order %v", group)
		}
		group = append(group[1:], group[0])
	}
}

func TestCachedSiblingGroups(t *testing.T) {
	p, err := ir.Parse([]byte(`
	volatile unsigned char x;
	void leaf(void) { x = 1; }
	void a(void) { leaf(); }
	void b(void) { x = 2; }
	void c(void) { x = 3; }
	void main(void) { a(); b(); c(); }
	`))
	if err != nil {
		t.Fatal(err)
	}
	cache := make(spliceCache)
	first, pcs := inlineWith(p, cache, true)
	if len(first.Funcs) != 1 || len(pcs) == 0 {
		t.Fatal("expected a single expanded caller")
	}
	pcs[0] = -1
	for _, keep := range []string{"", "leaf", "a", "b", "c", ""} {
		got, mapping := inlineWith(p, cache, false, keep)
		want, reference := inlineExcept(p, keep)
		if !reflect.DeepEqual(got, want) || !slices.Equal(mapping, reference) {
			t.Fatalf("cached group differs when keeping %q", keep)
		}
		if keep == "" && &got.Funcs[0].Code[0] != &first.Funcs[0].Code[0] {
			t.Fatal("identical group did not reuse its expansion")
		}
	}
}

// The first two calls move into main before their children are visited.
// The children are then siblings, even though they started in different files.
func TestInlineMovedSiblings(t *testing.T) {
	p, err := ir.Parse([]byte(`
 volatile unsigned char v;
 void a(void){v=1;}
 void b(void){v=2;}
 void left(void){a();v=3;}
 void right(void){b();v=4;}
 void main(void){right();left();v=5;}
 `))
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]ir.Func{}
	for _, f := range p.Funcs {
		byName[f.Name] = f
	}
	p.Funcs = []ir.Func{byName["left"], byName["right"], byName["a"], byName["b"], byName["main"]}
	p.Funcs[2].File = "a.c"
	p.Funcs[3].File = "b.c"
	cache := make(spliceCache)
	q, pcs := inlineWith(p, cache, true)
	for range 2 {
		if len(q.Funcs) != 1 || len(pcs) != len(byName["main"].Code) {
			t.Fatal("missing inlined body or main mapping")
		}
		body := q.Funcs[0].Code
		var values []uint64
		for _, i := range body {
			if i.Op == ir.OpConst {
				values = append(values, i.Value)
			}
		}
		if !slices.Equal(values, []uint64{2, 4, 1, 3, 5}) || body[pcs[0]].Origin != "b.c" || body[pcs[1]].Origin != "a.c" || body[pcs[2]].Value != 5 {
			t.Fatalf("values %v, main mapping %v", values, pcs)
		}
		q, pcs = inlineWith(p, cache, false)
	}
}

func TestSpliceInterleavedCallers(t *testing.T) {
	p, err := ir.Parse([]byte(`
 volatile unsigned char v;
 void a(void){v=1;}
 void b(void){v=2;}
 void c(void){v=3;}
 void d(void){v=4;}
 void left(void){c();a();}
 void right(void){b();d();}
 void main(void){right();left();v=5;}
 `))
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]ir.Func{}
	for _, f := range p.Funcs {
		byName[f.Name] = f
	}
	for j, name := range []string{"a", "b", "c", "d", "left", "right", "main"} {
		p.Funcs[j] = byName[name]
	}
	cache := make(spliceCache)
	q, pcs := inlineWith(p, cache, true)
	for _, name := range []string{"left", "right"} {
		if len(cache[spliceKey{call: &byName[name].Code[0]}].bodies) != 2 {
			t.Fatalf("expected both calls in %s to expand together", name)
		}
	}
	if len(q.Funcs) != 1 || len(pcs) != len(byName["main"].Code) {
		t.Fatal("missing caller or mapping")
	}
	body := q.Funcs[0].Code
	var values []uint64
	for _, i := range body {
		if i.Op == ir.OpConst {
			values = append(values, i.Value)
		}
	}
	if !slices.Equal(values, []uint64{2, 4, 3, 1, 5}) || body[pcs[0]].Value != 2 || body[pcs[1]].Value != 3 || body[pcs[2]].Value != 5 {
		t.Fatalf("values %v, main mapping %v", values, pcs)
	}
}
