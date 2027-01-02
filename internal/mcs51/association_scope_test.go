package mcs51

import "testing"

// A later, unevaluated arm can declare a name without changing the
// binding of an earlier lvalue. Only the selected update may execute.
func TestAssociationScope(t *testing.T) {
	m := buildTestImage(t, `
 typedef unsigned char byte;
 volatile byte input, first, second, third, calls;
 void main(void){
 byte x=input;
 {
    ++_Generic(calls++,int:0,default:x, long:(sizeof(enum{x=19}),calls++));
    first=x;
 }
 second=x;
 third=(byte[]){sizeof(enum{N=3}),[N]=++calls}[3];
 }`)
	for i := range 256 {
		m.start()
		m.write("input", uint64(i))
		m.until("@halt")
		if m.read("first") != 19 || m.read("second") != uint64(byte(i+1)) || m.read("third") != 1 || m.read("calls") != 1 {
			t.Fatalf("input %d: first=%d second=%d third=%d calls=%d", i, m.read("first"), m.read("second"), m.read("third"), m.read("calls"))
		}
	}
}

// The initializer sees an incomplete array of int. Its element type is
// already known even when an outer array has the same name.
func TestInferredArrayScope(t *testing.T) {
	m := buildTestImage(t, `
 volatile unsigned char result, index, count;
 void main(void){
    char a[3];
    {
        int a[]={sizeof a[0], sizeof(enum{K=3}), [K]=++count};
        result=a[0];
        index=a[K];
    }
 }`)
	m.start()
	m.until("@halt")
	if m.read("result") != 2 || m.read("index") != 1 || m.read("count") != 1 {
		t.Fatalf("element size=%d index=%d count=%d", m.read("result"), m.read("index"), m.read("count"))
	}
}

func TestTableInitializerScope(t *testing.T) {
	m := buildTestImage(t, `
 volatile unsigned char result;
 void main(void){
    char a[5];
    {
        static const unsigned char a[3]={sizeof a};
        result=a[0];
    }
 }`)
	m.start()
	m.until("@halt")
	if got := m.read("result"); got != 3 {
		t.Fatalf("table bound = %d, want 3", got)
	}
}

func TestNestedPrototypeScope(t *testing.T) {
	m := buildTestImage(t, `
 typedef unsigned char byte;
 volatile byte input,result;
 byte first(byte a[]){return a[0];}
 byte call(byte n,byte (*read)(byte a[n])){
    byte a[8]={42};
    return read(a)+n;
 }
 void main(void){result=call((input&7)+1,first);}
 `)
	for i := range 8 {
		m.start()
		m.write("input", uint64(i))
		m.until("@halt")
		if got := m.read("result"); got != uint64(i+43) {
			t.Fatalf("input=%d got %d", i, got)
		}
	}
}
