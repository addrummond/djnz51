package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"testing"
)

func TestAggregateValueCalls(t *testing.T) {
	const src = `
 typedef struct {unsigned x; unsigned char y;} Pair;
 volatile unsigned char command,sample,response;
 Pair a,b[2];
 Pair next(Pair p){p.x++;p.y+=2;return p;}
 Pair join(Pair a,Pair b){return (Pair){a.x+b.x,a.y+b.y};}
 void main(){
 while(1){
 if(command==3){while(1){}}
 unsigned char x=sample;
 a=(Pair){255+x,x};
 b[x&1]=a;
 b[x&1].x+=7;
 Pair c=join(next(a),next(b[x&1]));
 response=(c.x>>8)+c.y+next(c).y+a.x+b[x&1].y;
 }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compilePlaced(p, false, map[string]string{"a": "IDATA", "b": "XDATA"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := []byte{0, 1, 2, 3, 77, 127, 128, 255}
	var want []byte
	for _, x := range inputs {
		want = append(want, byte((519+2*int(x))>>8)+6*x+9)
	}
	runStorage(t, src, out, inputs, want)
}

func TestAggregateRepresentation(t *testing.T) {
	const src = `
 typedef union {unsigned char lo; unsigned long w;} U;
 typedef struct {unsigned a:4,b:5; unsigned __int24 v;unsigned char *ptr;} S;
 volatile unsigned char command,sample,response;
 unsigned char value;
 S a;
 U choose(int test,U x,U y){return test?x:y;}
 S step(S x){x.b++; x.v+=1; *x.ptr+=3;return x;}
 void main(){
 while(1){
 if(command==3){while(1){}}
 unsigned char x=sample;
 U u,v;
 u.w=0x12345678UL; v.w=0x87654321UL;
 U y=choose(x&1,u,v);
 value=x;
 a=(S){x,x,65535UL+x,&value};
 S b=step(a);
 response=y.lo+(y.w>>24)+a.b+b.b+b.a+(b.v>>16)+value;
 }
 }`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compilePlaced(p, false, map[string]string{"a": "XDATA"})
	if err != nil {
		t.Fatal(err)
	}
	inputs := []byte{0, 1, 2, 15, 16, 31, 32, 128, 255}
	var want []byte
	for _, x := range inputs {
		u := byte(0x21 + 0x87)
		if x&1 != 0 {
			u = 0x78 + 0x12
		}
		want = append(want, u+(x&31)+((x+1)&31)+(x&15)+1+x+3)
	}
	runStorage(t, src, out, inputs, want)
}
