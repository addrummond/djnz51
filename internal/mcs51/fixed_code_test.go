package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
	"github.com/addrummond/djnz51/internal/target"
)

func TestFixedCodeSurvey(t *testing.T) {
	p := irqProgram(t, `
 [[djnz51::code_at(0x1f00)]] const unsigned char calibration[8];
 [[djnz51::xdata]] unsigned char ram=47;
 const unsigned char *const refs[]={&ram,&ram};
 volatile unsigned char index,result;
 void tick(){}
 void main(){result=*refs[index]+calibration[index];}
 `, map[int]string{1: "tick"})
	if len(p.Addresses) == 0 {
		t.Fatal("expected RAM address initializers")
	}
	for _, trial := range []bool{false, true} {
		m := &searchMemo{survey: true, listing: true}
		priced, err := m.emitCandidate(p, trial, nil, nil, false, nil, 0, false, 0)
		if err != nil || priced.probe == nil {
			t.Fatalf("trial %v: expected a size probe, got %v", trial, err)
		}
		m.survey = false
		linked, err := priced.probe.rebuild()
		if err != nil || linked.Image == nil || !fitsFlash(linked) || compareImages(priced, linked) != 0 {
			t.Fatalf("trial %v: probe %d, linked %d: %v", trial, priced.size(), linked.size(), err)
		}
	}
}

func TestFixedCodeProbeBounds(t *testing.T) {
	m := Map{
		Interrupts: []Interrupt{{Address: 11}},
		FixedCode:  map[string]ir.CodeRange{"reserved": {Address: 8, Size: 1}},
		Locations:  map[string]place.Location{"ram": {Space: place.XDATA}},
	}
	entries := []ir.AddressInit{{Base: "ram"}}
	out := Output{Map: m, Image: map[uint32]byte{0: 0, 23: 1}, imageEnd: 24}
	if m.measurableData(entries, false) || !fitsFlash(out) {
		t.Fatal("a reservation in a vector gap needs a full link")
	}
	m.FixedCode["reserved"] = ir.CodeRange{Address: 23, Size: 1}
	if !m.measurableData(entries, false) || m.measurableData(entries, true) {
		t.Fatal("expected a full link only for the higher trial origin")
	}
	cost := pageCost{size: 2, end: 24}
	if fitsFlash(cost.onTarget(m)) || fitsFlash(out) {
		t.Fatal("missed a collision with the last byte")
	}
	m.FixedCode["reserved"] = ir.CodeRange{Address: 24, Size: 1}
	if !fitsFlash(cost.onTarget(m)) || !fitsFlash(out) {
		t.Fatal("a reservation after the last byte fits")
	}
	if m.measurableData([]ir.AddressInit{{Base: "reserved"}}, false) {
		t.Fatal("CODE pointers require relocation")
	}
}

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
