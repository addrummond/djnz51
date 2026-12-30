package mcs51

import (
	"strings"
	"testing"
)

func TestLiteralOperands(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 volatile unsigned long v;
 void main(){
 while(1){
 if(command==3){while(1){}}
 v=sample;
 v=v+0x1234ff01UL;
 response=v>>16;
 }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"ADDI [1]", "ADDCI [255]", "ADDCI [52]", "ADDCI [18]"} {
		if !strings.Contains(out.Listing, op) {
			t.Fatalf("missing %s in %s", op, out.Listing)
		}
	}
	runStorage(t, src, out, []byte{0, 1, 254, 255}, []byte{52, 52, 52, 53})
}

func TestLiteralSFRStore(t *testing.T) {
	out, err := Compile([]byte("[[djnz51::sfr(0x90)]] volatile unsigned char P;void main(){P=42;}"), false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.Frames["main"] != 0 || !strings.Contains(out.Listing, "MOVDI [144 42]") {
		t.Fatal(out.Listing)
	}
}
