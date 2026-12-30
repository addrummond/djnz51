package mcs51

import "testing"

func TestSignedWrapping(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 void main(void){for(;;){
   if(command==3) for(;;){}
   unsigned char x=sample;
   int a=32767+x;
   __int24 b=(__int24)8388607+x;
   long c=2147483647L+x;
   long long d=9223372036854775807LL+x;
   unsigned int product=x*x;
   response=(a<0) | ((b<0)<<1) | ((c<0)<<2) | ((d<0)<<3)
    | ((-a==a)<<4) | (((int)product<0)<<5)
    | (((a>>8)<0)<<6) | (((int)(unsigned int)65535==-1)<<7);
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 181, 182, 200, 255}, []byte{128, 223, 207, 207, 239, 239, 239})
}
