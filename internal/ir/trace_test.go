package ir

import (
	"slices"
	"testing"
)

func TestConstantLoopControl(t *testing.T) {
	p := mustParseIR(t, `
 volatile unsigned char input,output;
 void put(unsigned char x) {output=x;}
 void send(unsigned char n,unsigned char other) {
  unsigned char i;
  for(i=0;i<n;++i) {
   if(i==1) put(other);
   else put(input);
  }
 }
 void main(void){if(input)send(3,12);else send(3,91);}`)
	q, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	if q == p {
		t.Fatal("expected constant loop bounds from both calls")
	}
	for _, f := range q.Funcs {
		if f.Name != "send" {
			continue
		}
		for _, i := range f.Code {
			if i.Op == OpJmp || i.Op == OpJz {
				t.Fatalf("remaining branch: %+v", i)
			}
		}
	}
	for start := 0; start < 256; start++ {
		var want []access
		for j, prog := range []*Program{p, q} {
			m := newMachine(prog)
			seed := byte(start)
			m.read = func(name string) (uint64, error) { v := seed; seed += 41; return uint64(v), nil }
			if _, err := m.run("main"); err != nil {
				t.Fatal(err)
			}
			if j == 0 {
				want = m.trace
			} else if len(want) != 6 || !slices.Equal(want, m.trace) {
				t.Fatalf("%d: %v vs %v", start, want, m.trace)
			}
		}
	}
}

func TestDynamicLoopControl(t *testing.T) {
	for _, calls := range []string{"send(2);send(3);", "send(input);", "send(255);", "send(1);send(input);send(1);"} {
		p := mustParseIR(t, `volatile unsigned char input,output;
   void send(unsigned char n){for(unsigned char i=0;i<n;++i)output=input;}
   void main(){`+calls+"}")
		q, err := p.Evaluate()
		if err != nil || q != p {
			t.Fatalf("unexpected expansion for %s: %v", calls, err)
		}
	}
}
