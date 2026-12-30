package mcs51

import (
	"slices"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestWideParameterLayout(t *testing.T) {
	f := ir.Func{
		Params: []ir.Type{ir.Int, ir.Byte, ir.Ulong},
		Temps:  []ir.Type{ir.Int, ir.Ulong},
		Code:   []ir.Inst{{Op: ir.OpParam, Dst: 0, Value: 0}, {Op: ir.OpParam, Dst: 1, Value: 2}, {Op: ir.OpRet, X: -1}},
		Locals: []ir.Global{{Name: "local", Type: ir.Uint}},
	}
	p := plan{folded: make([]bool, len(f.Temps))}
	for _, tc := range []struct {
		leaf   bool
		params []int
		size   int
	}{{true, []int{20, 4, 22}, 8}, {false, []int{20, 22, 23}, 9}} {
		fr, n := layoutFrame(f, p, 20, tc.leaf)
		if !slices.Equal(fr.params, tc.params) || fr.locals["local"] != 20+tc.size-2 || n != tc.size {
			t.Fatalf("leaf=%v: frame %+v, size %d", tc.leaf, fr, n)
		}
		if fr.slots[0] != fr.params[0] || fr.slots[1] != fr.params[2] {
			t.Fatalf("extra copies of wide arguments: %+v", fr)
		}
	}
}

func TestWideParameters(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned char high(unsigned long x, unsigned char n){return x>>n;}
 unsigned char combine(unsigned char tag,unsigned int value,int sign){
    if (sign < 0) return tag + (value>>8);
    return tag + value;
 }
 unsigned char relay(unsigned char tag,unsigned long x,unsigned int word){
    unsigned char v = high(x, tag & 31);
    return combine(v, word, tag - 128) ^ (x>>16) ^ tag;
 }
 void main(){
   while(true){
    if(command==3){while(true){}}
    unsigned char b=sample;
    response=relay(b,0x89abcdefUL+b,0xa500U+b);
   }
 }
 `
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	m := out.Map
	if m.Stack != 4 || m.FrameBase["combine"] != m.FrameBase["high"] || m.FrameBase["relay"]+m.Frames["relay"] > m.FrameBase["high"] {
		t.Fatalf("unexpected frame overlay: %+v", m)
	}
	var inputs, want [256]byte
	for i := range inputs {
		b := byte(i)
		inputs[i] = b
		x := uint32(0x89abcdef) + uint32(b)
		v := byte(x >> (b & 31))
		if b < 128 {
			v += 0xa5
		} else {
			v += b
		}
		want[i] = v ^ byte(x>>16) ^ b
	}
	runStorage(t, src, out, inputs[:], want[:])
}

func TestWideParameterNestedArguments(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned char mix(unsigned int x, unsigned char y) {
    if (x) return (x>>8)^y;
    return 255;
 }
 void main(){
    while(true){
        if(command==3){while(true){}}
        response=mix(0x5500U,mix(0x8100U,sample));
    }
 }
 `
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 127, 128, 255}, []byte{0xd4, 0xd5, 0xab, 0x54, 0x2b})
}

func TestWideParameterCoalescing(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned char modify(unsigned long x) {
    x>>=24;
    return x;
 }
 void main(){
    for(;;){
        if(command==3){for(;;){}}
        unsigned long word=sample;
        word<<=24;
        response=modify(word)^(word>>24);
    }
 }
 `
	program, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	_, frames, _, err := layout(program, nil)
	if err != nil {
		t.Fatal(err)
	}
	fr := frames["modify"]
	if len(fr.locals) != 1 {
		t.Fatalf("missing mutable parameter slot: %+v", fr)
	}
	for _, addr := range fr.locals {
		if fr.params[0] != addr {
			t.Fatalf("parameter copy not elided: %+v", fr)
		}
	}
	out, err := compileProgram(program, false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 127, 128, 255}, []byte{0, 0, 0, 0, 0, 0})
}

func TestWideParameterLiveAfterCopy(t *testing.T) {
	f := ir.Func{
		Params: []ir.Type{ir.Uint}, Temps: []ir.Type{ir.Uint, ir.Uint},
		Locals: []ir.Global{{Name: "tmp", Type: ir.Uint}},
		Code:   []ir.Inst{{Op: ir.OpParam, Dst: 0}, {Op: ir.OpStore, Name: "tmp", X: 0}, {Op: ir.OpConst, Dst: 1}, {Op: ir.OpStore, Name: "tmp", X: 1}, {Op: ir.OpRet, X: 0}},
		Ret:    ir.Uint,
	}
	fr, _ := layoutFrame(f, plan{folded: make([]bool, 2)}, 8, true)
	if fr.params[0] == fr.locals["tmp"] {
		t.Fatal("mutable slot clobbers a live parameter")
	}
}

func TestStacklessExtraArguments(t *testing.T) {
	const src = `
 volatile unsigned char command; volatile unsigned char sample; volatile unsigned char response;
 unsigned char scale(char a,char b,char c,char d,char e){return d>>e;}
 unsigned char add(char a,char b,char c,char d,unsigned int e){
 return scale(a,b,c,d,1)+a+b+c+d+e;
 }
 void main(){while(true){
 if(command==3){while(true){}}
 response=add(1,2,3,sample,0x1234);
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 2, 255}, []byte{58, 61, 184})
}

func TestArgumentRegisterLifetime(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 unsigned char combine(unsigned char a,unsigned char b,unsigned char c){
  return a+2*b+4*c;
 }
 unsigned char nested(unsigned char x){return combine(x,3,7);}
 void main(){
 while(1){
 if(command==3){while(1){}}
 response=combine(sample,nested(sample),sample+1);
 }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	// The first argument must survive nested(), even though nested
	// writes every argument register. Only later arguments can stay there.
	if out.Map.Frames["main"] < 1 {
		t.Fatal(out.Listing)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 127, 255}, []byte{72, 79, 86, 193, 65})
}

func TestSavedByteUsesLocalSlot(t *testing.T) {
	f := ir.Func{
		Params: []ir.Type{ir.Byte}, Temps: []ir.Type{ir.Byte},
		Locals: []ir.Global{{Name: "v", Type: ir.Byte}},
		Code:   []ir.Inst{{Op: ir.OpParam, Dst: 0}, {Op: ir.OpStore, X: 0, Name: "v"}, {Op: ir.OpCall, Name: "work", Dst: -1}, {Op: ir.OpRet, X: -1}},
	}
	for _, v := range []bool{false, true} {
		f.Locals[0].Volatile = v
		fr, _ := layoutFrame(f, plan{folded: []bool{false}}, 32, false)
		if (fr.params[0] == fr.locals["v"]) == v || !v && fr.slots[0] != fr.params[0] {
			t.Fatalf("volatile=%v: %+v", v, fr)
		}
	}
}
