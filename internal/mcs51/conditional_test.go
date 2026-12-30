package mcs51

import "testing"

func TestConditionalSpills(t *testing.T) {
	const src = `
	volatile unsigned char command;
	volatile unsigned char sample;
	volatile unsigned char response;
	unsigned char buf[2];
	unsigned char f(unsigned char x,unsigned char y){ return x+y; }
	void main(){
		for(;;){
			if(command==3){for(;;){}}
			unsigned char i=0;
			buf[i++]=f(sample,(sample&1)?1:3);
			response=buf[0]+(sample>127?i:0);
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 127, 128, 255}, []byte{3, 2, 5, 128, 132, 1})
}
