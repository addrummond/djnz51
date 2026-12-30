package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/target"
)

func TestFixedCode(t *testing.T) {
	m := buildTestImage(t, `
 [[djnz51::code_at(0x1eff)]] const unsigned word;
 [[djnz51::code_at(0x1ffc)]] const unsigned char calibration[2];
 const unsigned char *saved=calibration+1;
 volatile unsigned result;
 volatile unsigned char index;
 void main(void){ result=word+calibration[index]+*saved; }`)
	for _, a := range []uint32{0x1eff, 0x1f00, 0x1ffc, 0x1ffd} {
		if _, ok := m.out.Image[a]; ok {
			t.Fatalf("wrote %#x", a)
		}
	}
	if m.out.Map.Code["calibration"] != 0x1ffc || m.out.Map.Code["word"] != 0x1eff {
		t.Fatal(m.out.Map.Code)
	}
	m.cpu.Code[0x1eff] = 0x20
	m.cpu.Code[0x1f00] = 1
	m.cpu.Code[0x1ffc] = 9
	m.cpu.Code[0x1ffd] = 7
	m.start()
	m.until("@halt")
	if got := m.read("result"); got != 0x130 {
		t.Fatalf("result %#x", got)
	}
	m.out.Map.Target, _ = target.Parse("efm8sb10f2g")
	if err := m.out.CheckFlash(); err == nil {
		t.Fatal("reservation outside device")
	}
}

func TestFixedCodeErrors(t *testing.T) {
	for _, decl := range []string{
		"const int x=2;",
		"int x;",
		"const int x[];",
		"const char *x;",
		"const volatile int x;",
		"const int x,y;",
		"const unsigned x; [[djnz51::code_at(0x401)]] const int y;",
		"const int x; [[djnz51::data]] extern const int x;",
	} {
		if _, err := Compile([]byte("[[djnz51::code_at(0x400)]] "+decl+" void main(){}"), false); err == nil {
			t.Error(decl)
		}
	}
	if _, err := Compile([]byte("[[djnz51::code_at(1)]] const int x; void main(){}"), false); err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("expected overlap, got %v", err)
	}
}

func TestLiteralPointerSpaces(t *testing.T) {
	m := buildTestImage(t, `
 volatile unsigned result;
 void main(){
 *(volatile unsigned char *)0xffe1=4;
 *(volatile unsigned char *)0xfe81=7;
 result=*(volatile unsigned char *)0xffe1+*(volatile unsigned char *)0xfe81+*(const unsigned *)0x1eff;
 }`)
	if strings.Contains(m.out.Listing, ".internal") || strings.Contains(m.out.Listing, ".external") {
		t.Fatal(m.out.Listing)
	}
	m.cpu.Code[0x1eff] = 3
	m.cpu.Code[0x1f00] = 2
	m.start()
	m.until("@halt")
	if m.read("result") != 526 || m.cpu.IRAM[0xe1] != 4 || m.cpu.XRAM[0x81] != 7 {
		t.Fatal(m.out.Listing)
	}
}
