package mcs51

import "testing"

func TestC11RecordMembers(t *testing.T) {
	const src = `
 struct Packet{unsigned char prefix; union {unsigned char low; unsigned word;}; unsigned char end;};
 struct Node{unsigned char value; struct Node *next;};
 struct Buffer{unsigned n; unsigned char tail[];};
 struct Packet packets[2]={{.word=0x7ff, .end=3},{.word=0x1234,.end=9}};
 volatile unsigned char command,sample,response;
 unsigned char read(struct Node *p){return p->next->value;}
 void main(void){
  while(1){
    if(command==3){while(1){}}
    unsigned char x=sample;
    unsigned char a[2]={0xff,[0]=x};
    struct Packet p={.word=0xff00U+x,.end=5};
    struct Node n={p.low,0};
    struct Node head={x,&n};
    unsigned k=x&1;
    response=read(&head)+packets[k].low+packets[k].end+a[0]+p.end+sizeof(struct Buffer);
  }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	inputs := []byte{0, 1, 2, 7, 22, 127, 128, 255}
	var want []byte
	for _, x := range inputs {
		extra := byte(2)
		if x&1 != 0 {
			extra = 0x34 + 9
		}
		want = append(want, x*2+extra+7)
	}
	runStorage(t, src, out, inputs, want)
}
