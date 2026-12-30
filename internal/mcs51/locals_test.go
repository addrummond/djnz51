package mcs51

import (
	"fmt"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestLocalLoops(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned char calls;
 unsigned char odd(unsigned char x) {++calls; return x&1;}
 unsigned char fold(unsigned char x) {
    unsigned char v=x;
    for(unsigned char i=0,j=7; i<8 && j<8; ++i,--j){
       if (i==2 || i==4) continue;
       unsigned char bit=(x >> j) & 1;
       if (bit && odd(i)) v^=1u << i;
       if (i==6) break;
    }
    return v;
 }
 void main(){
    for(;;){
       if(command==3){for(;;){}}
       calls=0;
       const unsigned char input=sample;
       unsigned char value=fold(input);
       {unsigned char input=~value; input|=0x40; value=input;}
       value^=calls;
       response=value;
    }
 }
 `
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var in, want [256]byte
	for b := range in {
		x := byte(b)
		in[b] = x
		v, calls := x, byte(0)
		for _, i := range []int{0, 1, 3, 5, 6} {
			if x&(1<<(7-i)) != 0 {
				calls++
				if i%2 == 1 {
					v ^= 1 << i
				}
			}
		}
		want[b] = (^v | 0x40) ^ calls
	}
	runStorage(t, src, out, in[:], want[:])
}

func TestLocalFrameContexts(t *testing.T) {
	const src = `
 volatile unsigned char shared;
 void next(){volatile unsigned char x=shared; ++x; shared=x;}
 void tick(){unsigned char x=shared; next(); shared=x;}
 void main(){while(true){volatile unsigned char x=shared;shared=x;}}
 `
	// Volatile locals require distinct frame bytes. With ordinary
	// locals only the interrupted value needs a slot across next().
	for _, tc := range []struct {
		src                 string
		foreground, handler int
	}{
		{src, 1, 2},
		{strings.ReplaceAll(src, "volatile unsigned char x", "unsigned char x"), 0, 1},
	} {
		p := irqProgram(t, tc.src, map[int]string{1: "tick"})
		out, err := compileProgram(p, false)
		if err != nil {
			t.Fatal(err)
		}
		m := out.Map
		if m.Frames["main"] != tc.foreground || m.Frames["tick"] != tc.handler || m.FrameBase["tick"] < m.FrameBase["main"]+tc.foreground || m.Stack != 17 {
			t.Fatal(m)
		}
		if _, ok := m.Frames["next"]; ok {
			t.Fatal("callee was not inlined")
		}
	}
}

func TestLocalRAMLimit(t *testing.T) {
	var src strings.Builder
	src.WriteString("void main(){")
	for i := range 31 {
		fmt.Fprintf(&src, "volatile unsigned long x%d=0UL;", i)
	}
	src.WriteString("}")
	p, err := ir.Parse([]byte(src.String()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = compileProgram(p, false); err == nil || !strings.Contains(err.Error(), "overflow") {
		t.Fatalf("expected overflow, got %v", err)
	}
}

func TestWideLocalUpdates(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 void main(){
    for(;;){
       if(command==3){for(;;){}}
       unsigned long v=sample;
       v<<=24;
       v|=0x55443322UL;
       v^=0xc0ff00ffUL;
       v&=0xfe000000UL;
       unsigned char shifts=0;
       do {
          ++shifts;
          if (shifts==2) continue;
          v>>=8;
       } while (shifts<4);
       response=v;
    }
 }
 `
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var in, want [256]byte
	for i := range in {
		in[i] = byte(i)
		want[i] = ((byte(i) | 0x55) ^ 0xc0) & 0xfe
	}
	runStorage(t, src, out, in[:], want[:])
}
