package mcs51

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/sim"
)

func TestDebounceBudget(t *testing.T) {
	src, err := os.ReadFile("../../benchmarks/debounce.c")
	if err != nil {
		t.Fatal(err)
	}
	out, err := Compile(src, true)
	if err != nil {
		t.Fatal(err)
	}
	// The pinned trial reference in docs/development/README.md is 73 programmed bytes.
	if 100*len(out.Image) > 105*73 {
		t.Errorf("debounce grew to %d bytes", len(out.Image))
	}
	if out.Map.Stack != 2 || out.Map.RAM != 13 || out.Map.MainReturns {
		t.Errorf("unexpected storage plan: %+v", out.Map)
	}
}

func TestDirectByteUpdates(t *testing.T) {
	src := []byte(`
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 volatile unsigned char counter;
 unsigned char equal(void) { return 255 == counter; }
 void main(void) {
    while (1) {
        if (command == 3) { while (1) {} }
        if (sample == 0) {
            --counter;
            response = counter;
        } else if (sample == 1) {
            ++counter;
            response = counter;
        } else if (sample == 2) {
            response = equal();
        } else {
            counter = 511;
            response = counter;
        }
    }
 }`)
	out, err := Compile(src, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"INC [", "DEC [", "MOVRI [6 1]"} {
		if !strings.Contains(out.Listing, op) {
			t.Fatalf("expected %s in\n%s", op, out.Listing)
		}
	}
	path := filepath.Join(t.TempDir(), "updates.hex")
	if err = out.Write(path); err != nil {
		t.Fatal(err)
	}
	var cmds []sim.Command
	for _, sample := range []byte{0, 2, 1, 2, 3, 1} {
		cmds = append(cmds, sim.Command{Command: sim.Sample, Sample: sample})
	}
	cmds = append(cmds, sim.Command{Command: sim.Finish})
	got, err := sim.Run(path, testMailbox(t, src, out.Map), cmds)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte{255, 1, 0, 0, 255, 0}) {
		t.Fatalf("byte updates returned %v", got)
	}
}

func TestUnrelatedStoreAndWideUpdate(t *testing.T) {
	out, err := Compile([]byte(`
 volatile unsigned char a;
 volatile unsigned char b;
 volatile unsigned int wide;
 void main(void) { b = a - 1; ++wide; }
 `), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Listing, "DEC [") || strings.Contains(out.Listing, "INC [") {
		t.Fatalf("unsafe in-place byte update:\n%s", out.Listing)
	}
	if !out.Map.MainReturns || out.Map.Stack != 2 || !strings.Contains(out.Listing, "ACALL main") {
		t.Fatal("returning entry point needs a call and a return address")
	}
}

func TestDirectLoadBarriers(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 unsigned long x;
 unsigned long update(){x=200;return 1;}
 void main(){
 while(1){
 if(command==3){while(1){}}
 x=sample;
 response=x+update();
 }
 }`
	// Exercise the IR's left-to-right load order with and without inlining.
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := (*searchMemo)(nil).emitProgram(p, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	inputs, want := []byte{0, 1, 254, 255}, []byte{1, 2, 255, 0}
	runStorage(t, src, out, inputs, want)
	opt, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, opt, inputs, want)
}

func TestDirectResultAndCallInput(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 unsigned long x;
 unsigned long bump(unsigned long v){return v+1UL;}
 void main(){
 while(1){
 if(command==3){while(1){}}
 x=((unsigned long)sample<<8)|255UL;
 x=x+1UL;
 x=bump(x);
 response=(x>>8)+x;
 }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 127, 254, 255}, []byte{2, 3, 129, 0, 1})
}
