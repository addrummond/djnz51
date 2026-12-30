package mcs51

import (
	"strings"
	"testing"
)

func TestSwitchDispatch(t *testing.T) {
	const src = `
	volatile unsigned char command;
	volatile unsigned char sample;
	volatile unsigned char response;
	unsigned char r;
	void main(){
		while(true){
			if(command==3){while(true){}}
			r=1;
			switch(sample){
			case 0: case 1: r+=2; break;
			case 255: r+=4;
			default: r+=8; break;
			case 2:
				switch((unsigned char)(sample+1)){
				case 3: r+=16; break;
				default: r=0;
				}
				r+=32;
			}
			response=r;
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 3, 254, 255}, []byte{3, 3, 49, 9, 9, 13})
}

func TestByteSwitchStorage(t *testing.T) {
	const src = `
	volatile unsigned char value;
	void main(){
		switch(value){
		case 1: switch(value){case 2: ++value;} break;
		case 3: --value;
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if n := out.Map.Frames["main"]; n != 1 {
		t.Fatalf("nested byte dispatch needs one saved selector byte, got %d\n%s", n, out.Listing)
	}
}

func TestMaskedSwitchChain(t *testing.T) {
	const src = `
	volatile unsigned char sample,command,response;
	void main() {
		for (;;) {
			if (command == 3) { for (;;) {} }
			switch(sample & 240) {
			case 128: response=1; break;
			case 96: response=2; break;
			case 0: response=3; break;
			default: response=4;
			}
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var in, want [256]byte
	for i := range in {
		in[i] = byte(i)
		switch i & 240 {
		case 128:
			want[i] = 1
		case 96:
			want[i] = 2
		case 0:
			want[i] = 3
		default:
			want[i] = 4
		}
	}
	runStorage(t, src, out, in[:], want[:])
}

func TestShortSwitchEntry(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 void main(void) {
  while (1) {
   if (command == 3) { while (1) {} }
   unsigned char result = 8;
   switch (sample) {
    case 0: result = 2; break;
    case 1: result = 5; break;
   }
   response = result;
  }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	// The first test can use the accumulator immediately after the volatile read.
	_, tail, ok := strings.Cut(out.Listing, "L7  MOVAD")
	_, tail, _ = strings.Cut(tail, "\n")
	next, _, _ := strings.Cut(tail, "\n")
	if !ok || !strings.Contains(next, "L8  JZ") {
		t.Fatal(out.Listing)
	}
	var inputs, want []byte
	for i := range 256 {
		inputs = append(inputs, byte(i))
		value := byte(8)
		if i == 0 {
			value = 2
		} else if i == 1 {
			value = 5
		}
		want = append(want, value)
	}
	runStorage(t, src, out, inputs, want)
}
