package mcs51

import (
	"strings"
	"testing"
)

const bankStores = `
 volatile unsigned char a;
 volatile unsigned char buf[8];
 void main(void){
  a=17; a++;
  buf[0]=1;buf[1]=2;buf[2]=3;buf[3]=4;
  buf[4]=5;buf[5]=6;buf[6]=7;buf[7]=8;
  for(;;){}
 }
`

func TestBankStores(t *testing.T) {
	out, err := Compile([]byte(bankStores), false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Data["buf"] != 8 || !strings.Contains(out.Listing, "SETBIT [211]") {
		t.Fatalf("%v\n%s", out.Map.Data, out.Listing)
	}
	c := atomicCPU(out)
	for range 200 {
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
	}
	for j := range 8 {
		if c.IRAM[8+j] != byte(j+1) {
			t.Fatal(c.IRAM[:20])
		}
	}
	if c.Direct(0xd0)&24 != 0 || c.IRAM[out.Map.Data["a"]] != 18 {
		t.Fatal("bank restore")
	}
}

func TestInterruptBankBytes(t *testing.T) {
	p := irqProgram(t, bankStores+`
 volatile unsigned char counter=7;
 void tick(){
 __asm__("MOV R0,#42\nMOV R2,#45\nMOV R3,#55");
 counter++;counter++;counter++;
 }
 `, map[int]string{1: "tick"})
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Log(out.Map.Data, out.Map.BankBytes)
	addr := out.Map.BankBytes["counter"]
	if addr < 8 || addr >= 16 || addr == 8 || addr == 10 || addr == 11 || out.Map.Data["counter"] != addr || !strings.Contains(out.Listing, "SETBIT [212]") {
		t.Fatal(out.Listing)
	}
	start := atomicCPU(out)
	seen := 0
	for range 100 {
		if err := start.Step(); err != nil {
			t.Fatal(err)
		}
		if start.Direct(0xd0)&24 != 16 {
			continue
		}
		seen++
		c := *start
		c.SetDirect(0x88, 0x20)
		for range 200 {
			if err := c.Step(); err != nil {
				t.Fatal(err)
			}
		}
		for j := range 8 {
			if c.IRAM[16+j] != byte(j+1) {
				t.Fatal(c.IRAM[:30])
			}
		}
		if c.Direct(0xd0)&24 != 0 || c.IRAM[addr] != 10 || c.IRAM[out.Map.Data["a"]] != 18 {
			t.Fatal(c.IRAM[:30])
		}
	}
	if seen != 9 {
		t.Fatal(seen)
	}
}

// Source markers may separate stores. Entering the middle of a banked
// sequence would skip the PSW update, so a real target ends the run.
func TestBankStoreBoundaries(t *testing.T) {
	var a Asm
	for i := range 8 {
		if i == 2 {
			a.sourceLabel("source")
		}
		if i == 4 {
			a.sourceLabel("target")
		}
		a.emit(opMOVDI, 24+i, i)
	}
	a.jump(opSJMP, "target")
	bindRegisterLabels(a.nodes)
	if _, n := storeRun(a.nodes, 0, 24); n != 4 {
		t.Fatalf("crossed branch target: %d stores", n)
	}
	a.nodes[1].fixup = &codeFixup{}
	if _, n := storeRun(a.nodes, 0, 24); n != 1 {
		t.Fatal("crossed code relocation")
	}
}

func TestBankThreeStores(t *testing.T) {
	var a Asm
	for i := range 8 {
		a.emit(opMOVDA, 24+i)
	}
	insertBankRuns(&a, []bankRun{{0, 8, 24}})
	image, _, _, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	if len(image) != 14 {
		t.Fatalf("got %d bytes", len(image))
	}
	c := atomicCPU(Output{Image: image})
	c.SetDirect(0xe0, 0x66)
	c.SetDirect(0xd0, 0xe4)
	for range 10 {
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if c.Direct(0xd0) != 0xe4 {
		t.Fatalf("PSW %02x", c.Direct(0xd0))
	}
	for i := range 8 {
		if c.IRAM[24+i] != 0x66 {
			t.Fatal(c.IRAM[:32])
		}
	}
}
