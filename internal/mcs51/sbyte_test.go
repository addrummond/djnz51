package mcs51

import "testing"

func TestSignedByteCalls(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 typedef signed char int8_t;
 static const int8_t offset[] = {-1, 1};
 int8_t shifts[2];
 int8_t shift(int8_t value, bool odd){
    return (value>>1)+offset[odd];
 }
 int relay(int8_t value, unsigned char raw){
    shifts[0]=shift(value, (raw&1)<<8);
    shifts[1]=value;
    return shifts[0] + (shifts[1]<0)*7;
 }
 void main(){
    while(true){
        if(command==3){while(true){}}
        unsigned char raw=sample;
        int v=relay(raw,raw);
        unsigned long wide=(int8_t)raw;
        int q=256/(int8_t)128;
        response=v+(wide>>24)+q;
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
		x := int(int8(i))
		v := (x >> 1) - 1 + 2*(i&1)
		if x < 0 {
			v += 7 + 255
		}
		want[i] = byte(v - 2)
	}
	runStorage(t, src, out, in[:], want[:])
}

func TestSignedByteCastDivision(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 void main(){
    while(true){
        if(command==3){while(true){}}
        response=(signed char)sample / 3;
    }
 }
 `
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 3, 127, 128, 129, 253, 255}, []byte{0, 1, 42, 214, 214, 255, 0})
}
