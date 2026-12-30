package ir

import (
	"strings"
	"testing"
)

func TestLiteralPool(t *testing.T) {
	const src = `
 unsigned char result;
 void emit(const char *s) { while (*s) result += *s++; }
 void relay(const char *p) { emit(p+1); }
 void main(void) {relay("Xab"); relay("Yc"); emit("d");}`
	for _, far := range []bool{false, true} {
		p, q, err := ParseUnitVariants([]Unit{{Source: []byte(src)}}, nil, MemoryModel{FarPointers: far})
		if err != nil {
			t.Fatal(err)
		}
		if q == nil || len(q.Tables) != 1 || len(p.Tables) != 3 || len(q.Funcs) != 3 {
			t.Fatal("expected a shared reader and wrapper")
		}
		for _, v := range []*Program{p, q} {
			m := newMachine(v)
			if _, err := m.run("main"); err != nil || m.mem["result"] != 138 {
				t.Fatal(err, m.mem)
			}
		}
	}
}

func TestLiteralPoolLimit(t *testing.T) {
	for _, n := range []int{252, 253} {
		src := `volatile char result; void read(const char *s){result=*s;} void main(void){read("x");read("` + strings.Repeat("y", n) + `");}`
		_, q, err := ParseUnitVariants([]Unit{{Source: []byte(src)}}, nil, MemoryModel{})
		if err != nil || (q != nil) != (n == 252) {
			t.Fatalf("payload %d: pooled=%t, %v", n+3, q != nil, err)
		}
	}
}
