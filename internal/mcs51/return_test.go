package mcs51

import "testing"

func TestLongReturnAcrossCalls(t *testing.T) {
	const src = `
 volatile unsigned char command; volatile unsigned char sample; volatile unsigned char response;
 unsigned long extend(unsigned char n){return 0x81234500UL+n;}
 unsigned long add(unsigned char x,unsigned char y){return extend(y)+x;}
 unsigned char lane;
 void main(){while(1){
 if(command==3){while(1){}}
 response=add(7,sample)>>(lane*8);
 lane=(lane+1)&3;
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{255, 255, 255, 255}, []byte{6, 0x46, 0x23, 0x81})
}
