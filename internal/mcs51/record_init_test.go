package mcs51

import "testing"

func TestRecordValuedInitializers(t *testing.T) {
	const src = `
 typedef unsigned char byte;
 struct Pair {byte a,b;};
 struct Box {byte tag; struct Pair p; byte end;};
 volatile byte sample, command, response, calls;
 struct Pair make(byte a) { ++calls; return (struct Pair){a,7}; }
 void main(void) {
   while (1) {
     if(command==3) while(1){}
     calls=0;
     byte x=sample;
     struct Pair p={x,2};
     struct Box a={3,p,4};
     struct Box b={.p=(struct Pair){5,x},.end=6};
     struct Box c={.p=make(x),.p.b=8};
     struct Pair pairs[]={p,make(x)};
     _Static_assert(sizeof pairs==4,"whole array elements");
     response = a.tag+a.p.a+a.p.b+a.end+b.tag+b.p.a+b.p.b+b.end+
               c.p.a+c.p.b+pairs[0].b+pairs[1].a+pairs[1].b+calls;
   }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, want []byte
	for i := range 256 {
		inputs = append(inputs, byte(i))
		want = append(want, byte(4*i+39))
	}
	runStorage(t, src, out, inputs, want)
}
