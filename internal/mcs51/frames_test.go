package mcs51

import (
	"bytes"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/sim"
)

func TestFrameOverlay(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned char leaf(unsigned char v){return v + 2;}
 unsigned char a(unsigned char v){return leaf(v) + v;}
 unsigned char b(unsigned char v){return leaf(v) + v + 1;}
 void main(void){
    while(1){
       if(command == 3){while(1){}}
       response = a(sample) + b(sample);
    }
 }
 `
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	m := out.Map
	if m.FrameBase["a"] != m.FrameBase["b"] || m.Frames["a"] == 0 || m.Frames["b"] == 0 {
		t.Fatalf("siblings did not overlap: %+v", m)
	}
	for _, sib := range []string{"a", "b"} {
		if m.FrameBase["main"]+m.Frames["main"] > m.FrameBase[sib] || m.FrameBase[sib]+m.Frames[sib] > m.FrameBase["leaf"] {
			t.Fatalf("caller and callee overlap: %+v", m)
		}
	}
	if m.Stack != 4+m.HelperStack || !stackFits(m) || m.FrameBase["leaf"]+m.Frames["leaf"] > m.RAM {
		t.Fatalf("bad bounds: %+v", m)
	}
	path := filepath.Join(t.TempDir(), "calls.hex")
	if err := out.Write(path); err != nil {
		t.Fatal(err)
	}
	got, err := sim.Run(path, testMailbox(t, []byte(src), m), []sim.Command{{Command: 1, Sample: 1}, {Command: 1, Sample: 255}, {Command: 3}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte{9, 1}) {
		t.Fatalf("calls destroyed saved values: %v", got)
	}
}

func TestUnusedCodeAndStaticIsolation(t *testing.T) {
	units := []ir.Unit{
		{Name: "a.c", Source: []byte(`static unsigned char x;
 unsigned char get(void);
 void main(void){x = get();}`)},
		{Name: "b.c", Source: []byte(`static unsigned char x;
 unsigned char get(void){return x;}`)},
	}
	build := func() Output {
		t.Helper()
		p, err := ir.ParseUnits(units)
		if err != nil {
			t.Fatal(err)
		}
		out, err := compileProgram(p, false)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	a := build()
	if len(a.Map.Data) != 2 || a.Map.Data["u0.x"] == a.Map.Data["u1.x"] {
		t.Fatalf("merged statics: %v", a.Map.Data)
	}
	units[1].Source = append(units[1].Source, []byte(`
 static const unsigned char tab[2]={0,1};
 unsigned char unused(unsigned char v){return tab[v & 1];}`)...)
	if b := build(); !reflect.DeepEqual(a.Image, b.Image) {
		t.Fatal("unused function or table changed image")
	}
}

func TestRepeatedStatementsReuseSlots(t *testing.T) {
	src := "volatile int x; void main(void){" + strings.Repeat("x = x + 1;", 150) + "}"
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Frames["main"] > 6 {
		t.Fatalf("excessive temporary space %d", out.Map.Frames["main"])
	}
}

func TestCrossFileRecursion(t *testing.T) {
	p, err := ir.ParseUnits([]ir.Unit{
		{Name: "a.c", Source: []byte("unsigned b(unsigned); unsigned a(unsigned n){if(n)return b(n-1)+n;return 1;} volatile unsigned x;void main(void){x=a(x);}")},
		{Name: "b.c", Source: []byte("unsigned a(unsigned); unsigned b(unsigned n){return a(n)+1;}")},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := compileProgram(p, false)
	if err != nil || out.Map.Recursion["a"].Depth < 2 {
		t.Fatalf("missing cross-unit recursion frame: %v %v", out.Map.Recursion, err)
	}
}

func TestPixelsBudget(t *testing.T) {
	paths := []string{"../../benchmarks/pixels/main.c", "../../benchmarks/pixels/pixels.c"}
	out, err := CompileFiles(paths, nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	// Each complete trial image has its own 5% ceiling.
	if 100*len(out.Image) > 105*184 {
		t.Errorf("pixel image uses %d bytes", len(out.Image))
	}
	if out.Map.Stack != 2 || out.Map.RAM != 12 || out.Map.SourceFiles["splat"] == "" {
		t.Fatalf("unexpected map %+v", out.Map)
	}
	base, ok := out.Map.Code["u1.splat_table"]
	if !ok || out.Image[uint32(base+15)] != 255 {
		t.Fatal("missing CODE table")
	}
}

func TestLiveWideOperations(t *testing.T) {
	src := []byte(`
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned int wide;
 int signed_value;
 unsigned char combine(unsigned char x,unsigned char y,unsigned char z){
     return (x + y) - z;
 }
 void main(void){
    while(1){
       if(command == 3){while(1){}}
       if(sample < 64){
           wide = 32769u >> (sample & 15);
           response = (wide >> 8) + (wide & 255);
       }else if(sample <= 127){
           signed_value = -1024 >> (sample & 15);
           response = signed_value;
       }else if(sample > 191){
           wide = 257u << (sample & 15);
           response = wide >> 8;
       }else{
           response = combine(sample, sample & 63, sample & 3);
       }
    }
 }
 `)
	out, err := Compile(src, false)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "wide.hex")
	if err = out.Write(path); err != nil {
		t.Fatal(err)
	}
	var cmds []sim.Command
	var want []byte
	for x := range 256 {
		cmds = append(cmds, sim.Command{Command: 1, Sample: byte(x)})
		n := x & 15
		var value int
		switch {
		case x < 64:
			word := 32769 >> n
			value = (word >> 8) + (word & 255)
		case x <= 127:
			value = -1024 >> n
		case x > 191:
			value = (257 << n) >> 8
		default:
			value = x + (x & 63) - (x & 3)
		}
		want = append(want, byte(value))
	}
	cmds = append(cmds, sim.Command{Command: 3})
	got, err := sim.Run(path, testMailbox(t, src, out.Map), cmds)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPressureAlignsLeafFrames(t *testing.T) {
	p, err := ir.Parse([]byte(`
	volatile unsigned char input;
	void a(){volatile unsigned char x; x=input;}
	void b(){volatile unsigned char x; x=input;}
	void deeper(){volatile unsigned int word; word=input; b();}
	void main(){a(); deeper();}
	`))
	if err != nil {
		t.Fatal(err)
	}
	plans := map[string]plan{}
	for _, f := range p.Funcs {
		plans[f.Name] = plan{folded: make([]bool, len(f.Temps))}
	}
	m, _ := allocate(p, plans, 8, true, bankPlan{})
	if m.FrameBase["a"] != m.FrameBase["b"] || m.FrameBase["a"] < m.CallFloor["deeper"] || m.Frames["a"] != 1 {
		t.Fatal(m)
	}
}

func TestFrameCacheInputs(t *testing.T) {
	p, err := ir.Parse([]byte(`
		unsigned int limit;
		unsigned int read(void){return limit;}
		unsigned int mix(unsigned int x){return (x+limit)*read();}
		void main(void){limit=mix(limit);}
	`))
	if err != nil {
		t.Fatal(err)
	}
	var f ir.Func
	for _, fn := range p.Funcs {
		if fn.Name == "mix" {
			f = fn
		}
	}
	if f.Name == "" {
		t.Fatal("missing mix")
	}
	memo := new(searchMemo)
	pl := memo.selection(f, nil, nil)
	for i, tc := range []struct {
		base   int
		leaf   bool
		bounds map[string]bound
	}{
		{8, false, nil},
		{9, false, nil},
		{9, true, nil},
		{8, false, map[string]bound{boundArg("mix", 0): 0}},
		{8, false, map[string]bound{"limit": 0}},
		{8, false, map[string]bound{"#read": 0}},
		{8, false, map[string]bound{"#read": 255}},
	} {
		pl.bounds = tc.bounds
		want, n := computeFrame(f, pl, tc.base, tc.leaf)
		for range 2 {
			got, size := layoutFrame(f, pl, tc.base, tc.leaf)
			if n != size || !reflect.DeepEqual(got, want) {
				t.Fatalf("case %d differs from full frame allocation", i)
			}
		}
		entries := 0
		pl.frames.entries.Range(func(_, _ any) bool { entries++; return true })
		if entries != i+1 {
			t.Fatalf("case %d: got %d distinct frames", i, entries)
		}
	}
}

func TestFrameCacheRelocation(t *testing.T) {
	f := frame{params: []int{5, 65}, slots: []int{0, 2, 67, literalBase + 1}, keep: 69, scratch: 73, locals: map[string]int{"x": 68}}
	g := f.rebase(-40)
	if !reflect.DeepEqual(g.params, []int{5, 25}) || !reflect.DeepEqual(g.slots, []int{0, 2, 27, literalBase + 1}) || g.keep != 29 || g.scratch != 33 || g.locals["x"] != 28 {
		t.Fatal(g)
	}
	if f.locals["x"] != 68 || f.params[1] != 65 || f.slots[2] != 67 {
		t.Fatal("template mutated")
	}
}

func TestFrameGraphRetry(t *testing.T) {
	p := irqProgram(t, "volatile unsigned char x; unsigned char leaf(unsigned char n){return n+1;} void tick(void){x++;} void main(void){for(;;)x=leaf(x);}", map[int]string{1: "tick"})
	m := &searchMemo{}
	facts := make([]*functionFacts, len(p.Funcs))
	_, _, plans, err := m.placeCandidate(p, nil, false, 0, nil, &overlayPlanner{original: p}, facts)
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := allocate(p, plans, 28, false, nil)
	for _, overlap := range []bool{false, true} {
		limit := plain.RAM + plain.Stack
		if overlap {
			limit--
		}
		got, frames := planFrames(p, facts).allocate(p, plans, 28, false, nil, limit)
		want, expected := allocate(p, plans, 28, overlap, nil)
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(frames, expected) {
			t.Fatalf("retry retained intermediate state, overlap %v", overlap)
		}
	}
}
