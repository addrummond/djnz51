package ir

import (
	"strings"
	"testing"
)

func TestInvariantConversion(t *testing.T) {
	const src = `
    volatile unsigned char src;
    volatile __float24 result;
    void fill(unsigned char n) {
        for (unsigned char j=0;j<7;j++) {
            result=(__float24)n;
            result=(__float24)n;
        }
    }
    void main(void){fill(src);}`
	p := mustParseIR(t, src)
	q := p.OptimizeLoopValues()
	if p == q {
		t.Fatal("missing loop rewrite")
	}
	count := func(p *Program) int {
		n := 0
		for _, f := range p.Funcs {
			if f.Name != "fill" {
				continue
			}
			for _, i := range f.Code {
				if i.Op == OpCall && strings.HasPrefix(i.Name, "__fp_cast_") {
					n++
				}
				if p == q && i.Op == OpJz && n != 1 {
					t.Fatal("conversion must precede loop test")
				}
			}
		}
		return n
	}
	if count(p) != 2 || count(q) != 1 {
		t.Fatalf("conversion counts %d and %d", count(p), count(q))
	}
	v := mustParseIR(t, strings.ReplaceAll(src, "(__float24)n", "(__float24)src"))
	if v.OptimizeLoopValues() != v {
		t.Fatal("moved a volatile conversion")
	}
}

func TestStoredComparison(t *testing.T) {
	const src = `volatile unsigned char input,output;
    void main(void) {
        unsigned char carry=0,total=0;
        for(unsigned char j=0;j<4;j++){
            carry=input>j;
            if(carry) total+=j;
            total+=carry;
        }
        output=total;
    }`
	p := mustParseIR(t, src)
	q := p.OptimizeLoopValues()
	if q == p {
		t.Fatal("missing comparison rewrite")
	}
	for input, want := range []int{0, 1, 3, 6, 10, 10} {
		m := newMachine(q)
		m.mem["input"] = uint64(input)
		if _, err := m.run("main"); err != nil || m.mem["output"] != uint64(want) {
			t.Fatalf("input %d: %v %v", input, m.mem, err)
		}
	}
}
