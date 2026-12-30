package mcs51

import "testing"

func TestExternStorage(t *testing.T) {
	const src = `
volatile unsigned char command, sample, response;
extern unsigned a[];
static unsigned char v;
int foo();
void main(void){
 while(1){
  if(command==3){while(1){}}
  extern unsigned char v;
  extern int delta;
  v=sample;
  a[2]=foo(v);
  response=(a[2]>>8)+delta;
 }
}
unsigned a[3];
extern unsigned a[];
_Static_assert(sizeof a==6,"composite array");
int delta=2;
int foo(int x){return x+240;}
`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 15, 16, 127, 128, 255}, []byte{2, 2, 3, 3, 3, 3})
}

func TestBlockPrototype(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 static int increment(char *p) { return *p + 1; }
 void main(void) {
   int increment(char *), bias = 2, add(int);
   while (1) {
     if (command == 3) while (1) {}
     char x = sample;
     response = add(increment(&x)) + bias;
   }
 }
 int add(int x) { return x + 3; }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 127, 255}, []byte{6, 7, 133, 5})
}
