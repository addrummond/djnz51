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
		q, err := ParseUnitsWithModel([]Unit{{Source: []byte(src)}}, nil, MemoryModel{FarPointers: far})
		if err != nil {
			t.Fatal(err)
		}
		if len(q.Tables) != 1 || len(q.Funcs) != 3 {
			t.Fatal("expected a shared reader and wrapper")
		}
		m := newMachine(q)
		if _, err := m.run("main"); err != nil || m.mem["result"] != 138 {
			t.Fatal(err, m.mem)
		}
	}
}

func TestLiteralPoolLimit(t *testing.T) {
	for _, n := range []int{252, 253} {
		src := `volatile char result; void read(const char *s){while(*s)result=*s++;} void main(void){read("x");read("` + strings.Repeat("y", n) + `");}`
		q, err := ParseUnitsWithModel([]Unit{{Source: []byte(src)}}, nil, MemoryModel{})
		if err != nil {
			t.Fatal(err)
		}
		if (len(q.Tables) == 1) != (n == 252) || len(q.Funcs) != 2 {
			t.Fatalf("payload %d: %d tables, %d functions", n+3, len(q.Tables), len(q.Funcs))
		}
	}
}

func TestLiteralReaderSelection(t *testing.T) {
	for _, body := range []string{
		"result = s[0];",
		"saved = s;",
		"saved = s; while (*s) result = *s++;",
		"result = *s; while (result) --result;",
	} {
		p, err := Parse([]byte(`volatile char result; const char *saved;
        void read(const char *s){` + body + `}
        void main(void){read("alpha");read("bravo");}`))
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Tables) != 2 || len(p.Funcs) != 3 {
			t.Fatalf("unexpected sharing for %s", body)
		}
	}
}
