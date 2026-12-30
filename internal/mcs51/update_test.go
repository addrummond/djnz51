package mcs51

import (
	"strings"
	"testing"
)

func TestUpdateConditions(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response;
	volatile unsigned char count;
	unsigned int word;
	signed char value;
	unsigned char flags;
	void main(){
		while(1){
			if(command==3){while(1){}}
			count=sample;
			word=(unsigned int)sample<<7;
			value=sample;
			flags=0;
			if(count--)flags|=1;
			if(++count==0)flags|=2;
			if(--count)flags|=4;
			if(word-- > 0)flags|=8;
			if(value<0)flags|=16;
			if(value>=5)flags|=32;
			if(value>126)flags|=64;
			if(value==8)flags|=128;
			response=flags^count^(word>>8);
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Listing, "DJNZ ") || !strings.Contains(out.Listing, "ADDCI [255]") || !strings.Contains(out.Listing, "ADDI [123]") {
		t.Fatal(out.Listing)
	}
	var in, want [256]byte
	for j := range in {
		in[j] = byte(j)
		flags := byte(0)
		for k, ok := range []bool{j != 0, j == 0, j != 1, j != 0, int8(j) < 0, int8(j) >= 5, int8(j) > 126, j == 8} {
			if ok {
				flags |= 1 << k
			}
		}
		want[j] = flags ^ byte(j-1) ^ byte((uint16(j)<<7-1)>>8)
	}
	runStorage(t, src, out, in[:], want[:])
}

func TestInPlaceArithmetic(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response;
	unsigned long wide;
	unsigned int word;
	int signed_word;
	unsigned char high;
	void main(){
		while(1){
			if(command==3){while(1){}}
			word=(unsigned int)sample<<8;
			--word;
			word+=1024UL;
			signed_word=word;
			high=signed_word>>10;
			wide=((unsigned long)sample<<24)|0xffffffUL;
			++wide;
			wide>>=1;
			response=(wide>>23)^high^(word>>8);
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var in, want [256]byte
	for j := range in {
		in[j] = byte(j)
		word := uint16(j)<<8 - 1 + 1024
		want[j] = byte(j+1) ^ byte(int16(word)>>10) ^ byte(word>>8)
	}
	runStorage(t, src, out, in[:], want[:])
}
