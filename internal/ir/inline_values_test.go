package ir

import (
	"reflect"
	"slices"
	"testing"
)

func TestWideValueAcrossUnits(t *testing.T) {
	p, err := ParseUnits([]Unit{
		{Name: "main.c", Source: []byte(`
            volatile unsigned char input, out;
            unsigned int scale(unsigned int x);
            void main(void) { out = scale(input) >> 4; }`)},
		{Name: "scale.c", Source: []byte(`
            unsigned int scale(unsigned int x) { return x * 17u + 8u; }`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	q := p.InlineValues()
	if len(q.Funcs) != 1 || q.Funcs[0].Name != "main" {
		t.Fatal("external arithmetic helper survived")
	}
	checkTrace(t, p, q)
	for x := 0; x < 256; x++ {
		m := newMachine(q)
		m.read = func(string) (uint64, error) { return uint64(x), nil }
		if _, err := m.run("main"); err != nil {
			t.Fatal(err)
		}
		if got, want := m.trace[len(m.trace)-1].value, uint64((17*x+8)/16&255); got != want {
			t.Fatalf("scale(%d): got %d, want %d", x, got, want)
		}
	}
}

func TestInlineValues(t *testing.T) {
	for name, src := range map[string]string{
		"copy": `
		void send(const unsigned char *a,unsigned char n){
			for(unsigned char i=0;i<n;++i) out=a[i];
		}
		void main(void){unsigned char a[2];a[0]=input;a[1]=input;send(a,2);}`,
		"conversion": `
		static inline int twice(signed char x){return x+x;}
		void main(void){if(input)out=twice(input)>>1;else out=7;}`,
		"index": `
		static inline unsigned char plus(unsigned char x){return x+1;}
		void main(void){unsigned char a[2];a[0]=plus(input);a[1]=input;a[input&1]=input;out=a[0];}`,
		"escape": `
		static inline unsigned char plus(unsigned char x){return x+1;}
		void update(unsigned char *p){if(input)*p=input;}
		void main(void){unsigned char x=plus(input);update(&x);out=x;}`,
		"volatile": `
		static inline unsigned char plus(unsigned char x){return x+1;}
		void main(void){volatile unsigned char x=plus(input);out=x;out=x;}`,
	} {
		t.Run(name, func(t *testing.T) {
			src = "volatile unsigned char input,out;" + src
			p := mustParseIR(t, src)
			q, err := p.Evaluate()
			if err != nil {
				t.Fatal(err)
			}
			r := q.InlineValues()
			if r == q {
				t.Fatal("missing inline expansion")
			}
			if !reflect.DeepEqual(p, mustParseIR(t, src)) {
				t.Fatal("modified original")
			}
			if name == "copy" && (len(r.Funcs) != 1 || len(r.Funcs[0].Objects) > 0) {
				t.Fatal("temporary array or copy call survived")
			}
			checkTrace(t, p, r)
		})
	}
}

func checkTrace(t *testing.T, p, q *Program) {
	t.Helper()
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
			} else if !slices.Equal(want, m.trace) {
				t.Fatalf("sample %d: %v vs %v", start, want, m.trace)
			}
		}
	}
}
