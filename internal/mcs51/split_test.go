package mcs51

import (
	"strings"
	"testing"
)

func TestAverageSpecialization(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 long a[8];
 long average(const long *a,unsigned char n){
    long sum=0;
    for(unsigned char i=0;i<n;i++) sum+=a[i];
    return sum/n;
 }
 void main(void){
    while(1){
       if(command==3){while(1){}}
       for(unsigned char i=0;i<8;i++) a[i]=(long)sample-128+i;
       long x=average(a,8);
       long y=average(a,4);
       response=x+3*y;
    }
 }`
	for _, dynamic := range []bool{false, true} {
		source := src
		if dynamic {
			source = strings.Replace(src, "average(a,4)", "average(a,(sample&7)+1)", 1)
		}
		out, err := Compile([]byte(source), false)
		if err != nil {
			t.Fatal(err)
		}
		if _, split := out.Map.Code["average.const1"]; split == dynamic {
			t.Fatalf("dynamic=%t split=%t size=%d", dynamic, split, len(out.Image))
		}
		var in, want [256]byte
		for i := range in {
			in[i] = byte(i)
			avg := func(n int) int { return ((i-128)*n + n*(n-1)/2) / n }
			n := 4
			if dynamic {
				n = i%8 + 1
			}
			want[i] = byte(avg(8) + 3*avg(n))
		}
		runStorage(t, source, out, in[:], want[:])
	}
}
