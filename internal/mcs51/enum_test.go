package mcs51

import "testing"

func TestWideEnumSwitch(t *testing.T) {
	const src = `
 enum Vendor { A=0x03eb0000, B=0x10c40000 };
 typedef enum { DEV_A=A|1, DEV_B=B|1 } Device;
 static_assert(sizeof(Device)==4);
 volatile unsigned char command,sample,response;
 volatile Device id;
 void main(void){
 for(;;){
 if(command==3){for(;;){}}
 id=(sample&1)?DEV_A:DEV_B;
 switch(id){
 case DEV_A:response=(unsigned char)(id>>16);break;
 case DEV_B:response=(unsigned char)(id>>24);break;
 default: response=0;
 }
 }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 255}, []byte{0x10, 0xeb, 0x10, 0xeb})
}
