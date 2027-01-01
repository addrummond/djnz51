package ir

import (
	"reflect"
	"testing"
)

func TestBindArguments(t *testing.T) {
	const src = `
	volatile unsigned char input, result;
	unsigned char combine(unsigned char a, unsigned char b, unsigned char c) {
		return a + b * c;
	}
	void main() { result=combine(5,input,1)+combine(5,input,2); }
	`
	p := mustParseIR(t, src)
	p, _ = p.FoldConstants()
	q := p.BindArguments()
	if q == p || len(q.Funcs[0].Params) != 2 || len(p.Funcs[0].Params) != 3 {
		t.Fatal(q.Funcs)
	}
	if err := q.Verify(); err != nil {
		t.Fatal(err)
	}
	for _, v := range []uint64{0, 1, 127, 255} {
		a, b := newMachine(p), newMachine(q)
		for _, m := range []*machine{a, b} {
			m.mem["input"] = v
			if _, err := m.run("main"); err != nil || m.mem["result"] != (10+3*v)&255 {
				t.Fatal(err, m.mem)
			}
		}
		if !reflect.DeepEqual(a.trace, b.trace) {
			t.Fatal(a.trace, b.trace)
		}
	}
}

func TestUnusedArgumentEvaluation(t *testing.T) {
	p := mustParseIR(t, `
 volatile int input, result, other;
 int take(int x,int unused,int y){return x+y;}
 void main(void){result=take(other,input++,4);}
 `)
	q := p.BindArguments()
	if len(q.Funcs[0].Params) != 1 {
		t.Fatal(q.Funcs[0].Params)
	}
	if err := q.Verify(); err != nil {
		t.Fatal(err)
	}
	a, b := newMachine(p), newMachine(q)
	for _, m := range []*machine{a, b} {
		if _, err := m.run("main"); err != nil || m.mem["input"] != 1 {
			t.Fatal(err, m.mem)
		}
	}
	if !reflect.DeepEqual(a.trace, b.trace) {
		t.Fatal(a.trace, b.trace)
	}
}

func TestBindArgumentsSharesUnchangedBodies(t *testing.T) {
	p := mustParseIR(t, `
	volatile int input, result;
	int unchanged(int x) { return x+1; }
	int add(int x, int y) { return x+y; }
	void main(void) { result = unchanged(input) + add(input, 3); }
	`)
	q := p.BindArguments()
	if q == p {
		t.Fatal("expected the literal argument to be bound")
	}
	for j, f := range p.Funcs {
		same := &f.Code[0] == &q.Funcs[j].Code[0]
		if same != (f.Name == "unchanged") {
			t.Fatalf("%s shared body = %v", f.Name, same)
		}
	}
	for _, prog := range []*Program{p, q} {
		if err := prog.Verify(); err != nil {
			t.Fatal(err)
		}
		m := newMachine(prog)
		m.mem["input"] = 7
		if _, err := m.run("main"); err != nil || m.mem["result"] != 18 {
			t.Fatal(err, m.mem)
		}
	}
}
