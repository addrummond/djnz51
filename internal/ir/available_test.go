package ir

import (
	"strings"
	"testing"
)

func TestAvailableArrayValues(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		reuse      bool
	}{
		{"join", "if(flag) unrelated();", true},
		{"diamond", "if(flag) unrelated();else side=9;", true},
		{"aliasing call", "if(flag) relay();", false},
		{"other path", "if(flag) buf[i]=3;", false},
		{"new index", "if(flag) ++i;", false},
		{"bypass store", "", false},
		{"escaping address", "if(flag) ptr=buf;", false},
		{"asm", "if(flag) __asm__(\"NOP\");", false},
		{"loop entry", "while(flag) side++;", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := "buf[i+1]=sample;"
			if tc.name == "bypass store" {
				store = "if(flag) " + store
			}
			src := `
 unsigned char buf[99];unsigned char *volatile ptr;
 volatile unsigned char flag,side,sample;
 void unrelated(void){side++;}
 void write(void){buf[4]=2;}
 void relay(void){write();}
 void main(void){
 unsigned char i=sample;
 ` + store + tc.body + ` side=buf[i+1];
 }`
			p := mustParseIR(t, src)
			q, _ := p.ReuseValues()
			if err := q.Verify(); err != nil {
				t.Fatal(err)
			}
			for _, f := range q.Funcs {
				if f.Name != "main" {
					continue
				}
				count := 0
				for _, i := range f.Code {
					if i.Op == OpALoad && strings.Contains(i.Name, "buf") {
						count++
					}
				}
				if (count == 0) != tc.reuse {
					t.Fatalf("loads=%d, want reuse %v, code %+v", count, tc.reuse, f.Code)
				}
			}
		})
	}
}

func TestAvailableArithmetic(t *testing.T) {
	p := mustParseIR(t, `
 volatile unsigned char input, flag;
 volatile unsigned a,b;
 void main(void){unsigned n=input;a=n*19;if(flag)flag=3;b=n*19;}`)
	q, _ := p.ReuseValues()
	if q == p {
		t.Fatal("missed repeated multiplication")
	}
	if err := q.Verify(); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, i := range q.Funcs[0].Code {
		if i.Op == OpMul {
			n++
		}
	}
	if n != 1 {
		t.Fatal(n)
	}
}

func TestAvailableCodeLookup(t *testing.T) {
	for _, tc := range []struct {
		between string
		want    int
	}{
		{"", 1}, {"i++;", 2},
	} {
		p := mustParseIR(t, `const unsigned char table[]={4,5,6};
   volatile unsigned char input,out;
   void main(void){unsigned char i=input;if(table[i]){`+tc.between+`out=table[i];}}`)
		q, _ := p.ReuseValues()
		m := newMachine(q)
		n := 0
		for _, i := range m.funcs["main"].Code {
			if i.Op == OpLookup {
				n++
			}
		}
		if n != tc.want {
			t.Fatalf("%q: %d lookups, want %d", tc.between, n, tc.want)
		}
		if _, err := m.run("main"); err != nil || m.mem["out"] != uint64(3+tc.want) {
			t.Fatal(err, m.mem)
		}
	}
}
