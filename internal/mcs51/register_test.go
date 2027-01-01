package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
	"strings"
	"testing"
)

func TestPeripheralRegisters(t *testing.T) {
	const header = `
    [[djnz51::sfr(0x90)]] volatile unsigned char P1;
    [[djnz51::sbit(P1, 2)]] volatile bool pin;
    [[djnz51::sfr(0xbd)]] volatile unsigned int ADC;
    `
	p, err := ir.ParseUnits([]ir.Unit{{Name: "main.c", Source: []byte(header + "void sample(void); void main(){sample();P1=ADC;}")}, {Name: "adc.c", Source: []byte(header + "void sample(){pin=2; if(pin) ADC=0x1234;}")}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := compileProgram(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Globals) != 3 || len(out.Map.Placement.Locations) != 0 || out.Map.Locations["pin"].Address != 0x92 {
		t.Fatalf("%+v", out.Map)
	}
	for _, op := range []string{"JNB main.", "SETBIT [146]"} {
		if !strings.Contains(out.Listing, op) {
			t.Fatal(out.Listing)
		}
	}
	for _, addr := range []byte{0x90, 0xbd, 0xbe} {
		found := false
		for pc, b := range out.Image {
			if (b&0xf8 == 0x88 || b&0xf8 == 0xa8) && out.Image[pc+1] == addr {
				found = true
			}
		}
		if !found {
			t.Fatalf("no direct transfer for %x: %s", addr, out.Listing)
		}
	}
}

func TestInvalidRegisters(t *testing.T) {
	for _, src := range []string{
		"[[djnz51::sfr(127)]] volatile unsigned char A;",
		"[[djnz51::sfr(255)]] volatile unsigned int A;",
		"[[djnz51::sbit(256, 0)]] volatile bool B;",
		"[[djnz51::sfr(0x90)]] volatile unsigned char P; [[djnz51::sbit(P, 8)]] volatile bool B;",
		"[[djnz51::sfr(0x91)]] volatile unsigned char P; [[djnz51::sbit(P, 0)]] volatile bool B;",
	} {
		if _, err := Compile([]byte(src+"void main(){}"), false); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
	if _, err := ir.ParseUnits([]ir.Unit{{Source: []byte("[[djnz51::sfr(128)]] volatile unsigned char A;void main(){}")}, {Source: []byte("[[djnz51::sfr(129)]] volatile unsigned char A;")}}); err == nil {
		t.Fatal("accepted conflicting addresses")
	}
}

func TestSaveRestoreSFR(t *testing.T) {
	out, err := Compile([]byte("[[djnz51::sfr(0x90)]] volatile unsigned char P;void main(){unsigned char save=P;P=42;P=save;}"), false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.FunctionBytes["main"] != 8 || !strings.Contains(out.Listing, "MOVRD [7 144]") || !strings.Contains(out.Listing, "MOVDR [144 7]") {
		t.Fatal(out.Listing)
	}
}

func TestTemporaryRegisters(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 unsigned int read_input(){return sample+256;}
 void main(){
  while(1){
   if(command==3){while(1){}}
   if(read_input()>=384) response=read_input()+read_input();
   else response=1;
  }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	// The compare can consume the return registers, but the first addend
	// needs only its low byte saved across the second call.
	if !strings.Contains(out.Listing, "MOVAR [6]") || out.Map.Frames["main"] != 1 {
		t.Fatal(out.Listing)
	}
	runStorage(t, src, out, []byte{0, 127, 128, 129, 255}, []byte{1, 1, 0, 2, 254})
}

func TestReuseDyingRegisterLanes(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 void main(){
  while(1){
   if(command==3){while(1){}}
   response=(((unsigned long)sample + 0x100UL) << 8) >> 9;
  }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Frames["main"] != 0 {
		t.Fatal(out.Listing)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 127, 128, 255}, []byte{128, 128, 129, 191, 192, 255})
}

func TestPeripheralBitOps(t *testing.T) {
	out, err := Compile([]byte("[[djnz51::sfr(0x90)]] volatile unsigned char P;[[djnz51::sbit(P, 2)]] volatile bool b;void main(){b=0;if(b)P=42;b=P;}"), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"CLRBIT [146]", "JNB main.", "MOVBITC [146]"} {
		if !strings.Contains(out.Listing, op) {
			t.Fatal(out.Listing)
		}
	}
}

// R7 is the only available register. Both ranges span the first ADD,
// so assigning it to the first definition would leave both INCs in DATA.
func TestRankedFramePromotion(t *testing.T) {
	var a Asm
	a.emit(opMOVDI, 32, 5)
	a.emit(opMOVDI, 33, 7)
	a.emit(opINC, 33)
	a.emit(opINC, 33)
	a.emit(opADD, 32)
	a.emit(opADD, 33)
	live := make([]byteSet, len(a.nodes)+1)
	for i := range live {
		live[i][0] = 0x7f
		if i >= 1 && i <= 4 {
			live[i].include(32)
		}
		if i >= 2 && i <= 5 {
			live[i].include(33)
		}
	}
	info := moveAnalysis{ranked: true}
	info.safe.include(32)
	info.safe.include(33)
	info.promote(a.nodes, live, make([]bool, len(a.nodes)), nil, nil, nil, false, new(moveScratch))
	for i, op := range []opcode{opMOVDI, opMOVRI, opINCR, opINCR, opADD, opADDR} {
		want := 7
		if i == 0 || i == 4 {
			want = 32
		}
		if n := a.nodes[i]; n.op != op || n.args[0] != want {
			t.Errorf("instruction %d: %s %v, want %s at %d", i, n.op, n.args, op, want)
		}
	}
}

func TestRegisterUpdates(t *testing.T) {
	for _, op := range []string{"INCA", "DECA"} {
		for _, tc := range []string{"dead", "live", "branch", "copy"} {
			var a Asm
			if tc == "branch" {
				a.Jump("JZ", "update")
			}
			a.Emit("MOVAR", 2)
			if tc == "branch" {
				a.Label("update")
			}
			a.Emit(op)
			dst := 2
			if tc == "copy" {
				dst = 3
			}
			a.Emit("MOVRA", dst)
			if tc == "live" {
				a.Emit("MOVDA", 10)
			}
			a.Emit("MOVDR", 11, dst)
			a.Emit("RET")
			reduceMoves(&a, &ir.Program{}, Map{RAM: 32, Placement: place.Result{DirectEnd: 32}})
			want := op
			if tc == "dead" || tc == "live" {
				want = op[:3] + "R"
			}
			found := false
			for i, n := range a.nodes {
				if n.op.String() == want {
					if tc == "live" && (i+1 == len(a.nodes) || a.nodes[i+1].op != opMOVAR || a.nodes[i+1].args[0] != dst) {
						t.Fatalf("missing reload after %s: %v", want, a.nodes)
					}
					found = true
				}
			}
			if !found {
				t.Fatalf("%s %s: expected %s, got %v", op, tc, want, a.nodes)
			}
		}
	}
}

func TestPreservingCallLiveness(t *testing.T) {
	for _, preserve := range []bool{false, true} {
		var a Asm
		a.Emit("MOVRI", 2, 77)
		a.Emit("MOVAI", 19)
		a.Jump("LCALL", "opaque")
		a.nodes[2].preservesRegisters = preserve
		a.Emit("MOVDR", 10, 2)
		a.Emit("MOVDA", 11)
		a.Emit("RLC")
		a.Emit("MOVDA", 12)
		a.Emit("RET")
		if got := liveBefore(&a.nodes[2], 1<<2); (got&(1<<2) != 0) != preserve {
			t.Fatalf("register mask %x for preserve=%v", got, preserve)
		}
		carry := carryLive(a.nodes, func(*node) (int, bool) { return 0, false })
		if carry[2] != preserve {
			t.Fatalf("carry live=%v for preserve=%v", carry[2], preserve)
		}
		reduceMoves(&a, &ir.Program{}, Map{RAM: 32, FrameBase: map[string]int{"opaque": 32}, Placement: place.Result{DirectEnd: 32}})
		for _, op := range []opcode{opMOVRI, opMOVAI} {
			found := false
			for _, n := range a.nodes {
				found = found || n.op == op
			}
			if found != preserve {
				t.Fatalf("%s for preserve=%v: %v", op, preserve, a.nodes)
			}
		}
	}
}

func TestPostfixRegisterUpdates(t *testing.T) {
	for _, tc := range []string{"forward", "live temporary", "live accumulator", "different source", "branch"} {
		var a Asm
		if tc == "branch" {
			a.Jump("JZ", "load")
		}
		source := 6
		if tc == "different source" {
			source = 5
		}
		a.Emit("MOVRD", 2, source)
		if tc == "branch" {
			a.Label("load")
		}
		a.Emit("MOVAR", 2)
		a.Emit("DECA")
		a.Emit("MOVRA", 6)
		a.Emit("MOVDR", 4, 2)
		a.Emit("MOVDR", 10, 4)
		a.Emit("MOVDR", 11, 6)
		if tc == "live temporary" {
			a.Emit("MOVDR", 12, 2)
		}
		if tc == "live accumulator" {
			a.Emit("MOVDA", 13)
		}
		a.Emit("RET")
		reduceMoves(&a, &ir.Program{}, Map{RAM: 32, Placement: place.Result{DirectEnd: 32}})
		update, forward := false, false
		for _, n := range a.nodes {
			if n.op == opDECR && n.args[0] == 6 {
				update = true
			}
			if n.op == opMOVRD && n.args[0] == 4 && n.args[1] == 6 {
				forward = true
			}
		}
		if update != (tc == "forward") || forward != (tc == "forward") {
			t.Errorf("%s: %v", tc, a.nodes)
		}
	}
}
