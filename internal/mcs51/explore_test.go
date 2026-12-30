package mcs51

import (
	"fmt"
	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
	"reflect"
	"strings"
	"testing"
)

func TestExplore(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 unsigned char mix(unsigned char a,unsigned int b){return (a^b)+(b>>8);}
 void step(void){
   unsigned int x=sample*257u;
   response=mix(sample+1,x);
 }
 void main(void){
   while(1){
     if(command==3){while(1){}}
     step();
   }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	baseline := Output{Image: ihex.Image{}}
	for i := 0; i < 1024; i++ {
		baseline.Image[uint32(i)] = 0
	}
	out := new(searchMemo).explore(p, baseline, false, nil)
	if out.Map.HelperStack != 0 || !stackFits(out.Map) || out.CheckFlash() != nil {
		t.Fatal(out.Map)
	}
	if again := new(searchMemo).explore(p, baseline, false, nil); !reflect.DeepEqual(out, again) {
		t.Fatal("non-deterministic size search")
	}
	var in, want [256]byte
	for i := range in {
		in[i] = byte(i)
		want[i] = byte(((i + 1) ^ i) + i)
	}
	runStorage(t, src, out, in[:], want[:])
}

func TestNestedStack(t *testing.T) {
	var a Asm
	a.Label("@start")
	a.Jump("LCALL", "helper")
	a.Jump("SJMP", "@start")
	a.Label("helper")
	a.Jump("LCALL", "leaf")
	a.Emit("RET")
	a.Label("irq")
	a.Emit("PUSH", 0xe0)
	a.Jump("JMP", "leaf")
	a.Label("leaf")
	a.Emit("RET")
	m := Map{Stack: 7, Interrupts: []Interrupt{{Handler: "irq", FirmwareManaged: true}}}
	if err := checkNested(&a, m); err != nil {
		t.Fatal(err)
	}
	m.Stack--
	if checkNested(&a, m) == nil {
		t.Fatal("accepted nested call with insufficient interrupt headroom")
	}
	a.nodes[1].label = "@start"
	m.Stack = 64
	if checkNested(&a, m) == nil {
		t.Fatal("accepted recursive machine calls")
	}
}

func TestPromotePrivateByte(t *testing.T) {
	for _, branch := range []bool{false, true} {
		var a Asm
		a.Emit("MOVDR", 70, 2)
		if branch {
			a.Jump("JZ", "use")
			a.Label("use")
		}
		a.Emit("INC", 70)
		a.Emit("MOVAD", 70)
		a.Emit("MOVDA", 8)
		a.Emit("RET")
		m := Map{Placement: place.Result{DirectEnd: 64}}
		reduceFrameMoves(&a, &ir.Program{}, m, map[string]frame{})
		if a.nodes[0].op == opMOVDR {
			t.Fatal("retained frame copy", a.nodes)
		}
		found := false
		for _, n := range a.nodes {
			if n.op == opINCR && n.args[0] == 2 {
				found = true
			}
		}
		if !found {
			t.Fatal(a.nodes)
		}
	}
}

func TestSearchWithFullUpperRAM(t *testing.T) {
	p, err := ir.Parse([]byte(`
 unsigned char upper[128],external[256];
 volatile unsigned char input,output;
 void main(){output=upper[input&127]+external[input];}
 `))
	if err != nil {
		t.Fatal(err)
	}
	out, err := emitSearch(p, false, nil, nil, true, nil, 2*outlinePasses)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.StackBase != 0 || out.Map.Placement.IndirectEnd != 256 || !stackFits(out.Map) {
		t.Fatal(out.Map)
	}
}

func TestPromoteJoinAndLoop(t *testing.T) {
	var a Asm
	a.Jump("JZ", "else")
	a.Emit("MOVDI", 70, 3)
	a.Jump("JMP", "loop")
	a.Label("else")
	a.Emit("MOVDI", 70, 6)
	a.Label("loop")
	a.Emit("DECR", 7)
	a.Emit("MOVDR", 9, 7)
	a.Emit("DEC", 70)
	a.Emit("MOVAD", 70)
	a.Jump("JNZ", "loop")
	a.Emit("RET")
	reduceFrameMoves(&a, &ir.Program{}, Map{Placement: place.Result{DirectEnd: 64}}, map[string]frame{})
	for i, want := range map[int]string{1: "MOVRI", 4: "MOVRI", 8: "DECR", 9: "MOVAR"} {
		n := a.nodes[i]
		if n.op.String() != want || n.args[0] != a.nodes[1].args[0] || n.args[0] == 7 {
			t.Fatal(a.nodes)
		}
	}
}

func TestPromoteBarriers(t *testing.T) {
	for _, barrier := range []string{"call", "pointer", "merge"} {
		var a Asm
		if barrier == "merge" {
			a.Jump("JZ", "read")
		}
		a.Emit("MOVDI", 70, 9)
		switch barrier {
		case "call":
			a.Jump("LCALL", "callee")
		case "pointer":
			a.Emit("MOVR0A")
			a.Emit("MOV@R0I", 1)
			for r := 1; r < 8; r++ {
				a.Emit("MOVDR", 10, r)
			}
		}
		a.Label("read")
		a.Emit("MOVAD", 70)
		a.Emit("MOVDA", 8)
		a.Emit("RET")
		a.Label("callee")
		a.Emit("RET")
		reduceFrameMoves(&a, &ir.Program{}, Map{Placement: place.Result{DirectEnd: 64}}, map[string]frame{})
		if a.nodes[0].op != opMOVDI && a.nodes[1].op != opMOVDI {
			t.Fatal(barrier, a.nodes)
		}
	}
}

func TestForwardPromotedRead(t *testing.T) {
	var a Asm
	a.Emit("MOVDD", 70, 0x90)
	a.Emit("MOVAD", 70)
	a.Emit("MOVDA", 8)
	a.Emit("RET")
	m := Map{Placement: place.Result{DirectEnd: 64}}
	reduceFrameMoves(&a, &ir.Program{}, m, map[string]frame{})
	if len(a.nodes) != 3 || a.nodes[0].op != opMOVAD || a.nodes[0].args[0] != 0x90 || a.nodes[1].op != opMOVDA {
		t.Fatal(a.nodes)
	}
}

func TestReuseSharedClear(t *testing.T) {
	var a Asm
	a.Emit("MOVDI", 8, 0)
	a.Emit("MOVDI", 9, 0)
	a.Emit("CLR A")
	a.Emit("MOVDA", 10)
	a.Emit("RET")
	reduceFrameMoves(&a, &ir.Program{}, Map{Placement: place.Result{DirectEnd: 64}}, map[string]frame{})
	if len(a.nodes) != 5 || a.nodes[0].op != opCLR_A {
		t.Fatal(a.nodes)
	}
	for j, n := range a.nodes[1:4] {
		if n.op != opMOVDA || n.args[0] != 8+j {
			t.Fatal(a.nodes)
		}
	}
}

func TestSelectFittingImage(t *testing.T) {
	small := Output{Image: ihex.Image{lastFlashAddress + 1: 1}}
	fits := Output{Image: ihex.Image{0: 1, lastFlashAddress: 1}}
	if compareImages(small, fits) <= 0 || compareImages(fits, small) >= 0 || fits.CheckFlash() != nil || small.CheckFlash() == nil {
		t.Fatal("flash range must take priority over occupied bytes")
	}
}

// The last two helpers can share a frame when kept out of line. Both
// should remain candidates even after many smaller single-use calls.
func TestExploreLargeCallGraph(t *testing.T) {
	var src, calls strings.Builder
	src.WriteString("volatile unsigned char command,sample,response,x;\n")
	var mask byte
	for i := 1; i <= 74; i++ {
		fmt.Fprintf(&src, "void step%d(void){x^=%d;}\n", i, i)
		fmt.Fprintf(&calls, "step%d();", i)
		mask ^= byte(i)
	}
	fmt.Fprintf(&src, `
 void first(void){unsigned char a[78];a[x&15]=sample; x+=a[x&15];}
 void second(void){unsigned char b[66];b[x&15]=sample; x+=b[x&15];}
 void main(void){
  for(;;){
   if(command==3){for(;;){}}
   x=sample;
   %s
   if(x==2)x++;
   unsigned int q=x;
   q*=sample;
   x=q>>8;
   first();second();
   response=x;
  }
 }`, calls.String())
	p, err := ir.Parse([]byte(src.String()))
	if err != nil {
		t.Fatal(err)
	}
	all, _ := inlineOnce(p)
	if choices := inlineChoices(p, all); len(choices) != 77 {
		t.Fatalf("got %d inlining choices, want 77", len(choices))
	}
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Map.Frames) != 3 {
		t.Fatal(out.Map.Frames)
	}
	for _, name := range []string{"first", "second"} {
		if _, ok := out.Map.Frames[name]; !ok {
			t.Fatal(out.Map.Frames)
		}
	}
	inputs := []byte{0, 1, 2, 127, 128, 255}
	var want []byte
	for _, x := range inputs {
		v := x ^ mask
		if v == 2 {
			v++
		}
		want = append(want, byte(uint16(v)*uint16(x)>>8)+2*x)
	}
	runStorage(t, src.String(), out, inputs, want)
}

const lastFlashAddress = 0x1ffe
