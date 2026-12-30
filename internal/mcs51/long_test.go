package mcs51

import "testing"

func TestSignedLongArithmetic(t *testing.T) {
	const src = `
	volatile unsigned char command;
	volatile unsigned char sample;
	volatile unsigned char response;
	unsigned char lane;
	long x;long y;long z;
	long divide(long v, long d){return v/d;}
	void main(){
		while(true){
			if(command==3){while(true){}}
			x=(long)((unsigned long)sample<<24);
			y=65537L;
			if(sample&1)y=-65537L;
			if (lane<4)z=divide(x,y);
			else if(lane<8)z=x%y;
			else if(lane<12)z=x/10;
			else if(lane<16)z=x>>13;
			else z=x<y;
			response=z>>((lane&3)*8);
			if(++lane==20)lane=0;
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for _, b := range []byte{0, 1, 2, 127, 128, 129, 130, 255} {
		x, y := int32(b)<<24, int32(65537)
		if b&1 != 0 {
			y = -y
		}
		var less int32
		if x < y {
			less = 1
		}
		for _, v := range []int32{x / y, x % y, x / 10, x >> 13, less} {
			for k := range 4 {
				inputs = append(inputs, b)
				want = append(want, byte(v>>(k*8)))
			}
		}
	}
	runStorage(t, src, out, inputs, want)
}

func TestWholeBankArithmetic(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response;
	unsigned char lane;
	unsigned long x,y,z;
	void main(){
		while(true){
			if(command==3){while(true){}}
			x=((unsigned long)sample<<24)+0xabcdefUL;
			y=65537UL+sample;
			if(lane<4)z=(x+1UL)*y;
			else if(lane<8)z=(x+1UL)/y;
			else if(lane<12)z=(x+1UL)%y;
			else z=(x^5UL)+((x+1UL)*y);
			response=z>>((lane&3)*8);
			if(++lane==16)lane=0;
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for _, b := range []byte{0, 1, 2, 127, 128, 254, 255} {
		x, y := uint32(b)<<24+0xabcdef, uint32(b)+65537
		for _, v := range []uint32{(x + 1) * y, (x + 1) / y, (x + 1) % y, (x ^ 5) + (x+1)*y} {
			for k := range 4 {
				inputs = append(inputs, b)
				want = append(want, byte(v>>(8*k)))
			}
		}
	}
	runStorage(t, src, out, inputs, want)
}

func TestWideCarryBoundaries(t *testing.T) {
	const src = `
	volatile unsigned char command,sample,response;
	volatile unsigned long x,y;
	unsigned long result;
	unsigned char lane;
	void main(){
		while(1){
			if(command==3){while(1){}}
			x=0xffffffffUL-sample;
			y=0x80000000UL+sample;
			if(lane<4)result=x*y;
			else if(lane<8)result=x/y;
			else result=x%y;
			response=result>>((lane&3)*8);
			if(++lane==12)lane=0;
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for _, b := range []byte{0, 1, 2, 127, 128, 254, 255} {
		x, y := uint32(0xffffffff)-uint32(b), uint32(0x80000000)+uint32(b)
		for _, v := range []uint32{x * y, x / y, x % y} {
			for k := range 4 {
				inputs = append(inputs, b)
				want = append(want, byte(v>>(8*k)))
			}
		}
	}
	runStorage(t, src, out, inputs, want)
}
