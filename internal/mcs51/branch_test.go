package mcs51

import (
	"strings"
	"testing"
)

func TestWideComparisonBranch(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 volatile long x;
 void main(){
   while(1){
     if(command==3){while(1){}}
     x=(long)sample-128L;
     if(x<0L)response=1;
     else if(x==0L)response=2;
     else if(x<=126L)response=3;
     else response=4;
   }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Listing, ".end") || !strings.Contains(out.Listing, "JNB main.") {
		t.Fatal(out.Listing)
	}
	runStorage(t, src, out, []byte{0, 127, 128, 129, 254, 255}, []byte{1, 1, 2, 3, 3, 4})
}
