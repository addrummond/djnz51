package mcs51

import "testing"

func TestAssignmentValue(t *testing.T) {
	const src = `
	volatile unsigned char command;
	volatile unsigned char sample;
	volatile unsigned char response;
	unsigned char x;
	unsigned char clamp(unsigned char v){
		if(v>13)v=13;
		return (x=v++);
	}
	void main(){
		while(true){
			if(command==3){while(true){}}
			unsigned int n;
			n=(x=(unsigned int)sample+1);
			response=(n>>8)+clamp(sample);
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 5, 12, 13, 14, 255}, []byte{0, 5, 12, 13, 13, 13})
}
