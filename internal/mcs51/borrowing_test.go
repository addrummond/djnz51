package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"testing"
)

func TestOverlayBorrowedBuffers(t *testing.T) {
	for _, target := range []string{"efm8ub2", "efm8lb1"} {
		m := deviceMachine(t, target, `
 volatile unsigned idx;
 volatile unsigned char result;
 unsigned char read_byte(volatile unsigned char *p){return p[idx];}
 unsigned char consume(volatile unsigned char *p){return read_byte(p);}
 void main(void){
   volatile unsigned char a[1300],b[1300];
   a[idx]=17; result=consume(a);
   b[idx]=25; result+=consume(b);
 }`)
		if end := m.out.Map.Placement.ExternalEnd; end != 1300 {
			t.Fatalf("%s used %d", target, end)
		}
		m.start()
		m.write("idx", 1299)
		m.until("@halt")
		if got := m.read("result"); got != 42 {
			t.Fatal(got)
		}
	}
}

func TestOverlayCalleeCapture(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned char *volatile saved;
 volatile unsigned char result;
 void retain(volatile unsigned char *p){saved=p+699;}
 void relay(volatile unsigned char *p){retain(p);}
 void main(void){
  volatile unsigned char a[700], b[700];
  a[699]=17;relay(a);
  b[699]=25;result=b[699];
  result+=*saved;
 }`)
	if end := m.out.Map.Placement.ExternalEnd; end < 1400 {
		t.Fatal(end)
	}
	m.start()
	m.until("@halt")
	if got := m.read("result"); got != 42 {
		t.Fatal(got)
	}
}

func TestPointerCaptureSummary(t *testing.T) {
	f := ir.Func{Name: "read", Params: []ir.Type{ir.Uint}, Locals: []ir.Global{{Name: "ptr", Type: ir.Uint}}, Temps: []ir.Type{ir.Uint, ir.Uint, ir.Byte}, Code: []ir.Inst{
		{Op: ir.OpParam, Dst: 0}, {Op: ir.OpStore, Name: "ptr", X: 0}, {Op: ir.OpLoad, Name: "ptr", Dst: 1}, {Op: ir.OpIndLoad, X: 1, Dst: 2}, {Op: ir.OpRet, X: 2},
	}}
	caller := ir.Func{Name: "relay", Params: []ir.Type{ir.Uint}, Temps: []ir.Type{ir.Uint}, Code: []ir.Inst{{Op: ir.OpParam, Dst: 0}, {Op: ir.OpCall, Name: "read", Args: []int{0}, Dst: -1}}}
	p := &ir.Program{Funcs: []ir.Func{f, caller}}
	if pointerCaptures(p).retains("relay", 0) {
		t.Fatal("private copy leaked")
	}
	for _, op := range []ir.Inst{{Op: ir.OpRet, X: 1}, {Op: ir.OpStore, Name: "global", X: 1}, {Op: ir.OpIndStore, X: 1, Y: 0}, {Op: ir.OpAsm, Args: []int{1}}} {
		f.Code[4] = op
		if !pointerCaptures(p).retains("relay", 0) {
			t.Fatal("missed escape through", op.Op)
		}
	}
}

func TestOverlayVariableIndex(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned count,result;
 void main(void){
   volatile unsigned char a[1300],b[1300];
   while(count){
     unsigned i=--count;
     a[i+500]=7;result+=a[i+500];
     b[i+500]=14;result+=b[i+500];
   }
 }`)
	if end := m.out.Map.Placement.ExternalEnd; end != 1300 {
		t.Fatal(end)
	}
	m.start()
	m.write("count", 2)
	m.until("@halt")
	if got := m.read("result"); got != 42 {
		t.Fatal(got)
	}
}

func TestOverlayChangingIndex(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned count,result;
 void main(void){
   volatile unsigned char a[700],b[700];
   a[501]=21;
   while(count){
     unsigned i=--count;
     b[501]=1;result+=b[501];
     a[i+500]=19; ++i; result+=a[i+500];
   }
 }`)
	m.start()
	m.write("count", 1)
	m.until("@halt")
	if got := m.read("result"); got != 22 {
		t.Fatal(got)
	}
}

func TestForwardCallResultUnderPressure(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned char input,result;
 unsigned char scan(void){return input++;}
 void main(void){
  unsigned char changed=scan();
  if(changed){
   volatile unsigned char data[1300];
   data[input]=42;
   result=data[input];
  }
 }`)
	if _, found := m.out.Map.Locations["@main.0.changed"]; found {
		t.Fatal("unnecessary call result spill")
	}
	for _, in := range []uint64{0, 1, 255} {
		m.start()
		m.write("input", in)
		m.until("@halt")
		if got := m.read("input"); got != (in+1)&255 {
			t.Fatal("wrong side effect", got)
		}
		if got := m.read("result"); in == 0 && got != 0 || in != 0 && got != 42 {
			t.Fatal("wrong branch", in, got)
		}
	}
}

func TestOverlayIndexJoin(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned count,result;
 volatile unsigned char flag;
 void tick(void){flag--;}
 void main(void){
  volatile unsigned char a[1300],b[1300];
  while(count){
   unsigned i=--count;
   a[i+500]=7;
   if(flag) tick();
   result+=a[i+500];
   b[i+500]=14;
   if(flag) tick();
   result+=b[i+500];
  }
 }`)
	if end := m.out.Map.Placement.ExternalEnd; end != 1300 {
		t.Fatal(end)
	}
	m.start()
	m.write("count", 2)
	m.write("flag", 3)
	m.until("@halt")
	if got := m.read("result"); got != 42 {
		t.Fatal(got)
	}
}
