package ir

import (
	"strings"
	"testing"
)

func TestStructPointerParameter(t *testing.T) {
	const header = `
		typedef struct { unsigned char high, mid, low; } total_t;
		typedef struct { unsigned char max_scaled; total_t tot; unsigned int count; } adcbuf_t;
		unsigned int inspect(unsigned char, const adcbuf_t *, unsigned char *, unsigned int);
	`
	p, err := ParseUnits(pair(header+`
		adcbuf_t adcbuf;
		unsigned char bytes[1];
		unsigned int result;
		void add(adcbuf_t *p){
			(p)->tot.low=7;
			++p->count;
			result=inspect(2,p,bytes,300);
		}
		void main(){
			(&adcbuf)->count=9;
			bytes[0]=3;
			add(&adcbuf);
		}
	`, header+`
		unsigned int inspect(unsigned char n,const adcbuf_t *b,unsigned char *a,unsigned int x){
			return n+(b->tot).low+b->count+a[0]+x;
		}
	`))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range p.Funcs {
		if f.Name == "inspect" && len(f.Params) != 3 || f.Name == "add" && len(f.Params) != 0 {
			t.Fatal(f.Params)
		}
	}
	m := newMachine(p)
	if _, err = m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 322 {
		t.Fatal(m.mem)
	}
}

func TestStructPointerDiagnostics(t *testing.T) {
	for _, tc := range [][2]string{
		{"void f(const S *p){++p->x;} void main(){f(&a);}", "const"},
		{"void f(const S *p){p->x++;} void main(){f(&a);}", "const"},
		{"void f(S *p){} void main(){int n; f(&n);}", "incompatible struct"},
		{"void f(S *p){} void main(){int a[2]; f(a);}", "incompatible struct"},
		{"void f(S *p); void f(char *p){} void main(){}", "conflicting"},
		{"void f(S p){} void main(){f(1);}", "incompatible struct argument"},
	} {
		if _, err := Parse([]byte("typedef struct {int x;} S; S a,b;" + tc[0])); err == nil || !strings.Contains(err.Error(), tc[1]) {
			t.Errorf("%s got %v, want %s", tc[0], err, tc[1])
		}
	}
}

func TestStructPointerSpecialization(t *testing.T) {
	p := mustParseIR(t, `
 typedef struct {int x;} S;
 S a,b;
 void update(S *p){++p->x;}
 void relay(S *p){update(p);}
 void main(){relay(&a);relay(&b);relay(&a);}
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["a.x"] != 2 || m.mem["b.x"] != 1 {
		t.Fatal(err, m.mem)
	}
}
