package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"testing"
)

func TestBorrowWideParameters(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response;
	unsigned char high(unsigned long x) {return x>>24;}
	unsigned char pass(unsigned long x) {return high(x) + (x>>8);}
	void main() {
		while(1) {
			if(command==3){while(1){}}
			unsigned long word=sample*0x01000300UL;
			response=pass(word);
		}
	}`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	q, skip := borrowInputs(p)
	if !skip["pass"][0] || !skip["high"][0] {
		t.Fatalf("missing forwarded argument: %v %v", skip, p.Funcs)
	}
	if err = p.Verify(); err != nil {
		t.Fatal(err)
	}
	for _, f := range q.Funcs {
		if f.Name == "main" {
			continue
		}
		for _, i := range f.Code {
			if i.Op == ir.OpLoad && i.Name != "@main.0.word" {
				t.Fatal(i)
			}
		}
	}
	out, err := (*searchMemo)(nil).emitArguments(q, false, nil, nil, false, skip)
	if err != nil {
		t.Fatal(err)
	}
	var in, want [256]byte
	for i := range in {
		in[i] = byte(i)
		want[i] = byte(i * 4)
	}
	runStorage(t, src, out, in[:], want[:])
}

func TestRequirePrivateStableArgument(t *testing.T) {
	for _, tt := range []struct{ name, body, caller string }{
		{"different locals", "return x;", "unsigned int a=sample,b=a+1; high(a); high(b);"},
		{"mutated parameter", "x++; return x;", "unsigned int a=sample; high(a);"},
		{"volatile source", "return x;", "volatile unsigned int a=sample; high(a);"},
		{"global source", "return x;", "high(sample);"},
		{"intervening write", "return x;", "unsigned int a=1; high(a++);"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p, err := ir.Parse([]byte("unsigned int sample; unsigned int high(unsigned int x){" + tt.body + "} void main(){" + tt.caller + "}"))
			if err != nil {
				t.Fatal(err)
			}
			_, skip := borrowInputs(p)
			if skip["high"][0] {
				t.Fatal("copied argument required")
			}
		})
	}
}
