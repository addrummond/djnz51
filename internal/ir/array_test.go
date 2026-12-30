package ir

import "testing"

func TestTypedArrayOffsets(t *testing.T) {
	p := mustParseIR(t, `
 unsigned long global[3]={0x12345678UL,[2]=0xfedcba98UL};
 int result;
 unsigned long high;
 static_assert(sizeof(global)==12);
 void write(int *p){*p++=-257; ++p; *p=514; p-=1; p[-1]+=p[1];}
 void relay(int *p){write(p-1);}
 void main(){
   int local[3]={1,2,3};
   relay(&local[1]);
   result=local[0]+local[1]+local[2];
   unsigned char i=3;
   high=global[--i]+global[0];
 }`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 773 || m.mem["high"] != 0x11111110 {
		t.Fatal(err, m.mem)
	}
}

func TestTypedArrayDiagnostics(t *testing.T) {
	for _, src := range []string{
		"unsigned long a[16384];void main(){}",
		"int a[2];void f(unsigned int *p){}void main(){f(a);}",
		"void f(int *p);void f(unsigned long *p){}void main(){}",
		"void f(int *p){}void g(unsigned long *p){f(p);}void main(){}",
		"const int x=2;void main(){int n=++x;}",
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}
