package ir

import (
	"reflect"
	"testing"
)

func TestFoldTargetArithmetic(t *testing.T) {
	const src = `
 volatile unsigned char input;
 volatile unsigned long result;
 void main(){
 if(input)result=((unsigned long)(signed char)255 + 3UL) << 8;
 else result=(unsigned int)(-7 % 3);
 if(input==2)result=1/0;
 }`
	p := mustParseIR(t, src)
	q, pcs := p.FoldConstants()
	if q == p || !reflect.DeepEqual(p, mustParseIR(t, src)) || len(pcs) != len(p.Funcs[0].Code) || len(q.Funcs[0].Code) >= len(pcs) {
		t.Fatal("invalid folded variant")
	}
	if err := q.Verify(); err != nil {
		t.Fatal(err)
	}
	for n, want := range []uint64{65535, 512} {
		a, b := newMachine(p), newMachine(q)
		for _, m := range []*machine{a, b} {
			m.mem["input"] = uint64(n)
			if _, err := m.run("main"); err != nil || m.mem["result"] != want {
				t.Fatal(err, m.mem)
			}
		}
		if !reflect.DeepEqual(a.trace, b.trace) {
			t.Fatal(a.trace, b.trace)
		}
	}
}

func TestFoldIntegerIdentities(t *testing.T) {
	const src = `
 volatile unsigned input;
 volatile unsigned result;
 unsigned id(unsigned n){return n;}
 void main(){
   unsigned x=input;
   unsigned char y=x;
   result=id((x*1u)/((y-y)|1u));
   result=1u*x;
   if(x) result=(-1L * (long)x);
   result=x*65535u;
   result=input%1u;
 }`
	p := mustParseIR(t, src)
	q, _ := p.SimplifyArithmetic()
	if err := q.Verify(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p, mustParseIR(t, src)) {
		t.Fatal("modified original IR")
	}
	for _, f := range q.Funcs {
		for _, i := range f.Code {
			if i.Op == OpMul || i.Op == OpDiv || i.Op == OpMod {
				t.Fatal("missed identity", i)
			}
		}
	}
	for _, n := range []uint64{0, 1, 255, 32768, 65535} {
		a, b := newMachine(p), newMachine(q)
		for _, m := range []*machine{a, b} {
			m.mem["input"] = n
			if _, err := m.run("main"); err != nil {
				t.Fatal(err)
			}
		}
		if !reflect.DeepEqual(a.trace, b.trace) {
			t.Fatalf("input %d: %v != %v", n, a.trace, b.trace)
		}
	}
}

func TestFoldDistinctReads(t *testing.T) {
	p := mustParseIR(t, `
 volatile unsigned port;
 volatile unsigned result;
 void main(){result=(port-port)*1u;}
 `)
	q, _ := p.SimplifyArithmetic()
	m := newMachine(q)
	m.read = func(string) (uint64, error) { return 8 - uint64(len(m.trace)), nil }
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.trace, []access{{"port", false, 8}, {"port", false, 7}, {"result", true, 1}}) {
		t.Fatal(m.trace)
	}
}

func TestForwardRemainder(t *testing.T) {
	for _, tc := range []struct {
		source  string
		forward bool
	}{
		{"unsigned char v; void main(){++v; v%=10;}", true},
		{"volatile unsigned char v; void main(){++v; v%=10;}", false},
		{"unsigned char v; volatile unsigned char cond; void main(){if(cond) ++v; v%=10;}", false},
		{"unsigned char v; volatile unsigned char port; void main(){++v; port=v; v%=10;}", false},
	} {
		p := mustParseIR(t, tc.source)
		q, _ := p.SimplifyArithmetic()
		if err := q.Verify(); err != nil {
			t.Fatal(err)
		}
		if (p != q) != tc.forward {
			t.Fatal(tc.source)
		}
		for _, n := range []uint64{0, 9, 255} {
			a, b := newMachine(p), newMachine(q)
			for _, m := range []*machine{a, b} {
				m.mem["v"] = n
				if _, err := m.run("main"); err != nil {
					t.Fatal(err)
				}
			}
			if a.mem["v"] != b.mem["v"] || !reflect.DeepEqual(a.trace, b.trace) {
				t.Fatal(tc.source, n, a.trace, b.trace)
			}
		}
	}
}
