package ir

import (
	"reflect"
	"testing"
)

func TestAssignmentValue(t *testing.T) {
	m := newMachine(mustParseIR(t, `
	volatile unsigned char index;
	volatile unsigned char buf[2];
	bool flag;
	int result;
	struct S {unsigned char status;}; struct S state;
	unsigned char f(){return (unsigned char)(state.status=257);}
	void main(){
		result=(buf[index++]=300);
		result+=(buf[0]+=257);
		result+=(flag=512);
		result+=f();
	}
	`))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 91 {
		t.Fatal(m.mem)
	}
	want := []access{{"index", false, 0}, {"index", true, 1}, {"buf[0]", true, 44}, {"buf[0]", false, 44}, {"buf[0]", true, 45}}
	if !reflect.DeepEqual(m.trace, want) {
		t.Fatalf("got %v want %v", m.trace, want)
	}
}

func TestVoidCastAndAssignmentChain(t *testing.T) {
	m := newMachine(mustParseIR(t, `
	unsigned char x;
	int result;
	void bump(){++x;}
	void main(){
		((void)0);
		(void)bump();
		(void)(result=x+=2);
		if((x=0))result=0;
	}
	`))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 3 || m.mem["x"] != 0 {
		t.Fatal(m.mem)
	}
}

func TestAssignmentConstraints(t *testing.T) {
	for _, body := range []string{"const int x=0; y=(x=1);", "y=(void)1;", "y=1+y=2;", "y=(1=0);", "y=1&&;", "y=1&&y=2;", "y=1||y+=2;"} {
		if _, err := Parse([]byte("int y; void main(){" + body + "}")); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestLogicalValuePrecedence(t *testing.T) {
	m := newMachine(mustParseIR(t, `
	int result;
	enum {mask=0 && (1/0), limit=1 || (1/0)};
	void main(){
		int x=3;
		if ((mask) && x ? 0 : limit) result++;
		result += (x && (x=0)) ? 64 : 2;
		result += x || (x=4);
		result += x;
	}
	`))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 8 {
		t.Fatal(m.mem)
	}
}
