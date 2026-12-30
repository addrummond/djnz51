package ir

import (
	"reflect"
	"testing"
)

func TestConditionalBranches(t *testing.T) {
	p := mustParseIR(t, `
	static_assert((1 ? -1 : 0u)==65535u);
	static_assert((0 ? 1/0 : 3)==3);
	const unsigned char values[]={0 ? 1 : 2};
	volatile unsigned char arg;
	volatile unsigned char index;
	unsigned char buf[2];
	unsigned int result;
	int bump(){++arg;return arg;}
	int combine(int a,int b){return 10*a+b;}
	void main(){
		arg=1;
		buf[index++]=combine(arg, arg ? bump() : 1/0);
		result=(arg ? 3 : 8)+(arg ? arg==2 ? 7 : 5 : 9);
		result+=values[0];
	}
	`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 12 || m.arrays["buf"][0] != 12 {
		t.Fatal(m.mem)
	}
	want := []access{{"arg", true, 1}, {"index", false, 0}, {"index", true, 1}, {"arg", false, 1}, {"arg", false, 1}, {"arg", false, 1}, {"arg", true, 2}, {"arg", false, 2}, {"arg", false, 2}, {"arg", false, 2}, {"arg", false, 2}}
	if !reflect.DeepEqual(m.trace, want) {
		t.Fatalf("got %v want %v", m.trace, want)
	}
}

func TestConditionalCommaAndShortCircuit(t *testing.T) {
	m := newMachine(mustParseIR(t, `
	int n;
	int result;
	void tick(int step){n+=step;}
	void main(){
		int a=1;
		if (!((a ? 0 : (n=4)), ((a && n==0) ? tick(a ? 7:5) : (void)0), (a=0)^1))
			n=100;
		result=(a && (n=9)) ? 0 : n;
		(a ? tick(3) : tick(2));
	}
	`))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 7 || m.mem["n"] != 9 {
		t.Fatal(m.mem)
	}
}

func TestConditionalErrors(t *testing.T) {
	for _, e := range []string{"x ? 1", "x ? : 3", "x ? 2 : f()", "x ? f() : 0", "f() ? 3 : 0", "x + ? 1 : 0"} {
		if _, err := Parse([]byte("int x;void f(){}void main(){x=" + e + ";}")); err == nil {
			t.Errorf("accepted %s", e)
		}
	}
}
