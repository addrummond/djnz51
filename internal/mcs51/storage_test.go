package mcs51

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
	"github.com/addrummond/djnz51/internal/sim"
)

func runStorage(t *testing.T, src string, out Output, inputs, want []byte) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "placed.hex")
	if err := out.Write(path); err != nil {
		t.Fatal(err)
	}
	var cmds []sim.Command
	for _, x := range inputs {
		cmds = append(cmds, sim.Command{Command: 1, Sample: x})
	}
	cmds = append(cmds, sim.Command{Command: 3})
	got, err := sim.Run(path, testMailbox(t, []byte(src), out.Map), cmds)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestStaticAliasesAndArrays(t *testing.T) {
	const src = `
 struct Pair {unsigned char x; unsigned int n;};
 struct Pair obj;
 static struct Pair *p = &obj;
 unsigned char sum;
 static unsigned char *q = &sum;
 unsigned char history[8];
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 void main(void){
    while(1){
       if(command == 3){while(1){}}
       p->n = obj.n + 129;
       p->x = history[sample & 7];
       history[sample & 7] = sample;
       *q = sum + obj.x;
       response = *q + (p->n >> 8);
    }
 }
 `
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"DATA", "IDATA", "XDATA"} {
		t.Run(space, func(t *testing.T) {
			out, err := compilePlaced(p, false, map[string]string{"obj": space, "history": space, "sum": space})
			if err != nil {
				t.Fatal(err)
			}
			loc := out.Map.Locations
			if loc["obj.x"].Space.String() != space || loc["obj.n"].Address != loc["obj.x"].Address+1 || loc["sum"].Space.String() != space {
				t.Fatal(loc)
			}
			runStorage(t, src, out, []byte{7, 15, 5, 7, 13}, []byte{0, 8, 8, 24, 29})
		})
	}
}

func TestPressureAndBitStorage(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned char external[256];
 unsigned char upper[128];
 _Bool a;
 _Bool b;
 void main(void){
   while(1){
     if(command == 3){while(1){}}
     if(sample==0){response=external[255]+upper[127]+a+b;}
     else{
       a=sample & 1;
       b=256;
       external[255]=sample;
       upper[127]=external[255]+1;
       response=upper[127]+a+b;
     }
   }
 }
 `
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compilePlaced(p, false, map[string]string{"a": "BIT", "b": "BIT"})
	if err != nil {
		t.Fatal(err)
	}
	loc := out.Map.Locations
	if loc["external"].Space != place.XDATA || loc["upper"].Space != place.IDATA || loc["a"].Space != place.BIT || loc["a"] == loc["b"] {
		t.Fatal(loc)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 255, 0}, []byte{0, 4, 4, 2, 1})
	for _, invalid := range []map[string]string{{"upper": "DATA"}, {"external": "BIT"}, {"missing": "DATA"}} {
		if o, e := compilePlaced(p, false, invalid); e == nil || len(o.Image) != 0 {
			t.Fatalf("accepted invalid pin %v", invalid)
		}
	}
}

func TestRejectOverlap(t *testing.T) {
	p, err := ir.Parse([]byte("unsigned char a;unsigned char b; void main(void){}"))
	if err != nil {
		t.Fatal(err)
	}
	m, _, _, err := layout(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	objects, _, _ := storageObjects(p, nil)
	m.Placement.Locations["a"] = m.Placement.Locations["b"]
	if checkStorage(p, m, objects) == nil {
		t.Fatal("overlapping direct allocations accepted")
	}
}

// Measure whole-image loss separately from the solver's weighted cost.
// The mailbox stays direct in every candidate so the protocol is identical.
func TestMeasuredPlacementLoss(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned char a[60];
 unsigned char b[56];
 unsigned char c[40];
 void main(void){
    while(1){
       if(command==3){while(1){}}
       a[0]=a[0]+sample;
       b[0]=a[0]+1;
       c[0]=b[0]+1;
       response=c[0]+a[0];
    }
 }
 `
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	auto, err := compileProgram(p, true)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, auto, []byte{0, 1, 127, 255}, []byte{2, 4, 2, 0})
	spaces := []string{"DATA", "IDATA", "XDATA"}
	best, legal := 8192, 0
	var bestRegions []string
	for _, a := range spaces {
		for _, b := range spaces {
			for _, c := range spaces {
				pin := map[string]string{"a": a, "b": b, "c": c, "command": "DATA", "response": "DATA", "sample": "DATA"}
				out, e := compilePlaced(p, true, pin)
				if e != nil {
					if !strings.Contains(e.Error(), "memory placement") {
						t.Fatal(e)
					}
					continue
				}
				legal++
				runStorage(t, src, out, []byte{0, 1, 127, 255}, []byte{2, 4, 2, 0})
				if len(out.Image) < best {
					best = len(out.Image)
					bestRegions = []string{a, b, c}
				}
			}
		}
	}
	if legal == 0 || len(auto.Image) < best {
		t.Fatalf("bad enumeration: legal %d, best %d", legal, best)
	}
	t.Logf("%d legal layouts, auto %d bytes (%v), best %d bytes (%v), loss %d", legal, len(auto.Image), auto.Map.Placement.Locations, best, bestRegions, len(auto.Image)-best)
}

func TestSamplingBudget(t *testing.T) {
	out, err := CompileFiles([]string{"../../benchmarks/sampling.c"}, nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if 100*len(out.Image) > 105*393 {
		t.Fatalf("sampling grew to %d programmed bytes", len(out.Image))
	}
	if out.Map.Placement.Locations["adcbuf"].Space != place.DATA {
		t.Fatal(out.Map.Placement)
	}
}

func TestWordPatterns(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned int n;
 unsigned char x;
 unsigned char y;
 void main(void){
     while(1){
         if(command==3){while(1){}}
         x=sample;
         y=255-x;
         n=((x & 3)<<8)+y;
         if(n>512u){++n;}
         if(x>y){response=n>>3;}
         else{response=n>>8;}
     }
 }
 `
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for x := range 256 {
		y := 255 - x
		n := ((x & 3) << 8) + y
		if n > 512 {
			n++
		}
		shift := 8
		if x > y {
			shift = 3
		}
		inputs = append(inputs, byte(x))
		want = append(want, byte(n>>shift))
	}
	runStorage(t, src, out, inputs, want)
}

func TestUpdateBranches(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned int n;
 unsigned char x;
 unsigned char y;
 unsigned char addend;
 void main(void){
    while(1){
       if(command == 3){while(1){}}
       x = sample;
       n = 65280u + x;
       ++n;
       if(n == 0){response = 2;}
       else {
          addend = 42;
          y = x + addend;
          if(y < x){response = 1;}else{response = 0;}
       }
    }
 }
 `
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compilePlaced(p, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want [256]byte
	for i := range inputs {
		inputs[i] = byte(i)
		if i == 255 {
			want[i] = 2
		} else if i+42 > 255 {
			want[i] = 1
		}
	}
	runStorage(t, src, out, inputs[:], want[:])
}

func TestTargetLayoutQueries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "layout.c")
	const src = `#include <stddef.h>
#include <stdint.h>
#include <stdalign.h>
typedef struct { uint24_t total; alignas(uint16_t) uint16_t count; } Stats;
struct Buffer { uint8_t flags; Stats stats; uint32_t last; };
union View { uint8_t byte; uint32_t all; };
static_assert(alignof(int[8])==1 && alignof(void *)==1);
static_assert(alignof(struct Buffer)==1 && sizeof(struct Buffer)==10);
static_assert(offsetof(union View, all)==0);
static_assert(offsetof(struct Buffer, stats)==1);
static_assert(offsetof(Stats, count)==3);
static_assert(offsetof(struct Buffer, stats.count)==4);
static_assert(offsetof(struct Buffer, last)==6);
static_assert(sizeof(offsetof(struct Buffer, last))==sizeof(size_t));
alignas(0) static alignas(struct Buffer) struct Buffer buf;
volatile uint8_t output;
void main(void) {
 alignas(alignof(Stats)) uint8_t value=output;
 buf.flags=value;
 buf.stats.total=value;
 buf.stats.count=value;
 buf.last=value;
 output=buf.flags + buf.stats.total + buf.stats.count + buf.last;
 while(1){}
}`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"DATA", "IDATA", "XDATA"} {
		out, err := CompilePlaced([]string{path}, nil, nil, false, map[string]string{"buf": space})
		if err != nil {
			t.Fatal(err)
		}
		loc := out.Map.Locations
		for field, offset := range map[string]int{"flags": 0, "stats.total": 1, "stats.count": 4, "last": 6} {
			got := loc["buf."+field]
			if got.Space.String() != space || got.Address != loc["buf.flags"].Address+offset {
				t.Fatal(loc)
			}
		}
	}
}

func TestConditionalJoinWidths(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 void main(void){
   while(1){
     if(command==3){while(1){}}
     unsigned char x=sample;
     unsigned char low=(x&1)?x*7u:x*5u;
     unsigned int wide=(x&2)?x*513u:x*259u;
     response=low+(wide>>8);
   }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for x := 0; x < 256; x++ {
		k, w := 5, 259
		if x&1 != 0 {
			k = 7
		}
		if x&2 != 0 {
			w = 513
		}
		inputs = append(inputs, byte(x))
		want = append(want, byte(x*k+((x*w)>>8)))
	}
	runStorage(t, src, out, inputs, want)
}

func TestNarrowConditionalArms(t *testing.T) {
	p, err := ir.Parse([]byte(`volatile unsigned char sample, response;
 void main(void) {response = sample ? sample*7u : sample*5u;}`))
	if err != nil {
		t.Fatal(err)
	}
	f := p.Funcs[0]
	d := byteDemand(f, nil)
	arms := 0
	for _, i := range f.Code {
		if i.Op == ir.OpStore && strings.HasPrefix(i.Name, "@conditional.") {
			arms++
			if d.narrow[i.Name] != 1 || d.need[i.X] != 1 {
				t.Fatalf("wide conditional arm %v: %v", i, d.need)
			}
		}
	}
	if arms != 2 {
		t.Fatalf("expected both arms, got %d", arms)
	}
}

func TestInferredBitStorage(t *testing.T) {
	const src = `
	volatile unsigned char command,sample,response,hardware;
	unsigned char state,other;
	[[djnz51::data]] unsigned char pinned;
	unsigned char escaped;
	void update(unsigned char *p){*p=1;}
	void main(void){
		while(1){
			if(command==3){while(1){}}
			switch(state){case 0: ++state;break;default: state=0;}
			pinned=1;hardware=1;other=sample;update(&escaped);
			response=state+other+hardware+escaped+pinned;
		}
	}`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	q, err := p.PropagateBits()
	if err != nil {
		t.Fatal(err)
	}
	flags := bitCandidates(q)
	if len(flags) != 1 || !flags["state"] {
		t.Fatalf("inferred flags %v", flags)
	}
	q.Bools = flags
	out, err := compilePlaced(q, false, map[string]string{"state": "BIT"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Locations["pinned"].Space != place.DATA || len(out.Map.RAMRegions) != 1 {
		t.Fatalf("unexpected placement requirements %v", out.Map.RAMRegions)
	}
	runStorage(t, src, out, []byte{0, 1, 127, 255}, []byte{4, 4, 131, 2})
}
