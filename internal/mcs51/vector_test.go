package mcs51

import (
	"strings"
	"testing"
)

func TestDeviceInterrupts(t *testing.T) {
	out, err := Compile([]byte("[[djnz51::interrupt(4)]] void uart(void) {} [[djnz51::interrupt(7)]] void smb(void) {} void main(){}"), false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Image[0x23] != 2 || out.Image[0x3b] != 2 || strings.Contains(out.Listing, "CLRBIT") || strings.Count(out.Listing, "RETI") != 1 || strings.Count(out.Listing, "MOVDI") != 1 {
		t.Fatal(out.Listing)
	}
	if strings.Count(out.Listing, "PUSH") != 4 || strings.Count(out.Listing, "POP") != 2 || strings.Count(out.Listing, "JMP @irq.return") != 2 {
		t.Fatal(out.Listing)
	}
	for _, irq := range out.Map.Interrupts {
		addr := uint32(irq.Address)
		target := int(out.Image[addr+1])<<8 | int(out.Image[addr+2])
		if target != out.Map.Code[irq.Handler] || out.Image[uint32(target)] != 0xc0 {
			t.Fatal(irq, out.Listing)
		}
	}
	for _, src := range []string{"[[djnz51::interrupt(22)]] void f() {}", "[[djnz51::interrupt(7)]] void f() {} [[djnz51::interrupt(7)]] void g() {}"} {
		if _, err := Compile([]byte(src+" void main(){}"), false); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

func TestInterruptWrites(t *testing.T) {
	var a Asm
	a.Label("handler")
	a.Jump("JZ", "other")
	a.Jump("LCALL", "callee")
	a.Jump("JMP", "@irq.return")
	a.Label("other")
	a.Emit("MOVBITC", 0xf1)
	a.Emit("MOVDR", 4, 7)
	a.Jump("JMP", "@irq.return")
	a.Label("callee")
	a.Emit("INCDPTR")
	a.Emit("XCHR6")
	a.Emit("MOVR0A")
	a.Emit("RET")
	labels := map[string]int{"handler": 0, "other": 4, "callee": 8}
	got := interruptWrites(a.nodes, labels, "handler")
	var want byteSet
	for _, addr := range []int{0xd0, acc, 0xf0, 4, 0x82, 0x83, 6, 0} {
		want.include(addr)
	}
	if got != want {
		t.Fatalf("writes %x want %x", got, want)
	}
	delete(labels, "callee")
	got = interruptWrites(a.nodes, labels, "handler")
	for _, addr := range savedRegisters {
		if !got.has(addr) {
			t.Fatalf("unresolved call omitted %x", addr)
		}
	}
}

func TestConditionalInterruptExit(t *testing.T) {
	var a Asm
	a.Label("handler")
	a.Jump("JNZ", "@irq.return")
	a.Emit("MULAB")
	a.Jump("JMP", "@irq.return")
	writes := interruptWrites(a.nodes, map[string]int{"handler": 0}, "handler")
	if !writes.has(0xf0) {
		t.Fatal("missing B on the fallthrough path")
	}
}
