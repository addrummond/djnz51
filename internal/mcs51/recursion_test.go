package mcs51

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/sim"
)

func TestDirectRecursion(t *testing.T) {
	for _, tc := range []struct {
		name, body, run string
		inputs, want    []byte
	}{
		{"tail", `unsigned char rotate(unsigned char n,unsigned char a,unsigned char b){
 if(!n)return a;
 return rotate(n-1,b,a);
 }`, "response=rotate(n,n,n+1);", []byte{0, 1, 200, 201, 255}, []byte{0, 2, 200, 202, 0}},
		{"factorial", `[[djnz51::max_depth(8)]] unsigned int fact(unsigned int n){
 if(n<=1)return 1;
 return n*fact(n-1);
 }`, "unsigned int v=fact(n); response=v^(v>>8);", []byte{0, 1, 5, 8, 7, 2}, []byte{1, 1, 120, 0x9d ^ 0x80, 0x13 ^ 0xb0, 2}},
		{"float-product", `float fact(float n){
 if(n<=1)return 1;
 return n*fact(n-1);
 }`, "response=fact(n);", []byte{0, 1, 3, 5}, []byte{1, 1, 6, 120}},
		{"float-quotient", `float ratio(unsigned char n){
 if(!n)return 1;
 return 16/ratio(n-1);
 }`, "response=ratio(n);", []byte{0, 1, 2, 3}, []byte{1, 16, 1, 16}},
		{"indexed-parameter", `unsigned char sum(unsigned char n){
 if(!n)return 0;
 unsigned char child=sum(n-1);
 return child+(&n)[0];
 }`, "response=sum(n);", []byte{0, 1, 4, 6}, []byte{0, 1, 10, 21}},
		{"multiple", `[[djnz51::max_depth(8)]] unsigned int fib(unsigned int n){
 if(n<2)return n;
 return fib(n-1)+fib(n-2);
 }`, "response=fib(n);", []byte{0, 1, 2, 6, 8, 3}, []byte{0, 1, 1, 8, 21, 2}},
		{"wide", `[[djnz51::max_depth(60)]] unsigned long sum(unsigned char n){
 if(!n)return 0;
 return n*65537UL+sum(n-1);
 }`, "unsigned long v=sum(n); response=(v>>24)^v;", []byte{0, 1, 40, 59, 5}, []byte{0, 1, 0x03 ^ 0x34, 0x06 ^ 0xea, 15}},
		{"mixed", `unsigned char total;
 [[djnz51::max_depth(5)]] void walk(unsigned char n){
 if (!n)return;
 if(n&1){walk(n-1);return;}
 unsigned char x=n+1;
 walk(n-1);
 total=total*3+x;
 }`, "total=0; walk(n); response=total;", []byte{0, 1, 2, 4, 9, 3}, []byte{0, 0, 3, 14, 156, 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "volatile unsigned char command,sample,response;" + tc.body + `
 void main(){for(;;){if(command==3){for(;;){}} unsigned char n=sample;` + tc.run + "}}"
			p, err := ir.Parse([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			out, err := compileProgram(p, false)
			if err != nil {
				t.Fatal(err)
			}
			runStorage(t, src, out, tc.inputs, tc.want)
		})
	}
}

// The simulator sends Finish (3) and expects the depth trap as its
// breakpoint. Returning from the call would write response instead.
func TestRecursionOverflow(t *testing.T) {
	const src = `volatile unsigned char command,sample,response;
 [[djnz51::max_depth(2)]] unsigned char sum(unsigned char n){
  if(n<=1)return n;
  return n+sum(n-1);
 }
 void main(){for(;;){response=sum(command)+sample;}}`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compilePlaced(p, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "depth.hex")
	if err := out.Write(path); err != nil {
		t.Fatal(err)
	}
	m := out.Map
	for _, f := range p.Funcs {
		if f.Name != "sum" {
			continue
		}
		for pc, i := range f.Code {
			if i.Op != ir.OpJmp || i.Target != pc {
				continue
			}
			addr, ok := m.Code[fmt.Sprintf("sum.%d", pc)]
			if !ok {
				t.Fatal("missing trap address")
			}
			box := sim.Mailbox{Ready: uint16(m.Code["main"]), Done: uint16(addr), Command: uint16(m.Data["command"]), Sample: uint16(m.Data["sample"]), Response: uint16(m.Data["response"])}
			if _, err := sim.Run(path, box, []sim.Command{{Command: sim.Finish}}); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("missing depth trap")
}

func TestAutomaticDepth(t *testing.T) {
	const src = `volatile unsigned char command, sample, response;
 unsigned int sum(unsigned int n){if(!n)return 0;return n+sum(n-1);}
 [[djnz51::max_depth(5)]] unsigned int fixed(unsigned int n){if(!n)return 0;return n+fixed(n-1);}
 void main(){for(;;){
 if(command==3){for(;;){}}
 unsigned char n=sample;
 response=sum(n)+fixed(n&3);
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	auto, fixed := out.Map.Recursion["sum"], out.Map.Recursion["fixed"]
	if !auto.Automatic || auto.Depth < 10 || auto.Depth > 129 || fixed.Depth != 5 || fixed.Automatic {
		t.Fatal(out.Map.Recursion)
	}
	n := auto.Depth - 1
	expected := byte(n*(n+1)/2 + (n&3)*((n&3)+1)/2)
	runStorage(t, src, out, []byte{0, 1, 8, byte(n), 2}, []byte{0, 2, 36, expected, 6})
}

func TestDepthUnderPressure(t *testing.T) {
	const src = `volatile unsigned char command, sample, response;
 unsigned char buf[256];
 unsigned int sum(unsigned int n){if(!n)return 0;return n+sum(n-1);}
 void main(){for(;;){
 if(command==3){for(;;){}}
 unsigned char n=sample;
 buf[n]=command;
 response=sum(n)+buf[n];
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	n := out.Map.Recursion["sum"].Depth - 1
	if n < 8 || n >= 128 {
		t.Fatal(n)
	}
	runStorage(t, src, out, []byte{byte(n), 0}, []byte{byte(n*(n+1)/2 + 1), 1})
}
