package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"testing"
)

func TestPointerSpaces(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 static const unsigned char weights[4]={[1]=5,[2]=9,[3]=17};
 unsigned char buf[8];
 unsigned char weight(const unsigned char *p){return *p;}
 void write(unsigned char *p, unsigned char x){
    *p++=x;
    *p=x+1;
    --p;
    p[0]+=p[1];
 }
 void forward(unsigned char *p, unsigned char x){write(p+1,x);}
 void copy(unsigned char dst[],const unsigned char src[]){dst[1]=src[0];}
 void main(){
    for(;;){
       if(command==3){for(;;){}}
       unsigned char scratch[4]={};
       unsigned char n=sample;
       forward(buf+2,n);
       copy(scratch,&buf[3]);
       response=scratch[1]+weight(weights+(n&3));
    }
 }
 `
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var in, want [256]byte
	for k := range in {
		in[k] = byte(k)
		want[k] = byte(2*k+1) + [4]byte{0, 5, 9, 17}[k&3]
	}
	for _, space := range []string{"DATA", "IDATA", "XDATA"} {
		t.Run(space, func(t *testing.T) {
			out, err := compilePlaced(p, false, map[string]string{"buf": space})
			if err != nil {
				t.Fatal(err)
			}
			if out.Map.Locations["buf"].Space.String() != space {
				t.Fatal(out.Map.Locations)
			}
			runStorage(t, src, out, in[:], want[:])
		})
	}
}

func TestIndexedRemainder(t *testing.T) {
	const src = `
 volatile unsigned char command;
 volatile unsigned char sample;
 volatile unsigned char response;
 unsigned char digits[4];
 void main(){
    for(;;){
       if(command==3){for(;;){}}
       unsigned long x=0x81000000UL+sample;
       unsigned char i=1;
       digits[i+1]=2+(unsigned char)(x%13)*7;
       x/=13;
       response=digits[2]+x;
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
		v := uint32(i) + 0x81000000
		want[i] = byte(2 + (v%13)*7 + v/13)
	}
	runStorage(t, src, out, in[:], want[:])
}
