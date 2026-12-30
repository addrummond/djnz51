package ir

import (
	"strings"
	"testing"
)

func TestRestrictedLoads(t *testing.T) {
	const params = "B *restrict p, B *restrict q"
	const body = "B old=*p; *q=7; return old+*p;"
	for _, tc := range []struct {
		name, params, body string
		reuse              bool
	}{
		{"same array", params, body, true},
		{"loop", params, "B sum=0; while(i--){B old=*p; *q=7; sum+=old+*p;} return sum;", true},
		{"modified before join", params, "B *r=p; if(i)r=q; B old=*r; *q=7; return old+*r;", false},
		{"after call", params, "change();" + body, true},
		{"array declarator", "B p[restrict], B q[restrict]", body, true},
		{"typedef", "P restrict p, P restrict q", body, true},
		{"copy and offset", params, "B *r=p+1; B old=r[i]; q[i]=7; return old+r[i];", true},
		{"full pointers", params, "B *r=p,*s=q; B old=*r; *s=7; return old+*r;", true},
		{"same root", params, "B *r=p; B old=*p; *r=7; return old+*p;", false},
		{"new offset", params, "B old=p[i]; *q=7; return old+p[i+1];", false},
		{"changed pointer", params, "B old=*p; ++p; *q=7; return old+*p;", false},
		{"other width", params, "B old=*p; *q=7; return old+*(unsigned*)p;", false},
		{"unknown store", params, "B old=*p; *unknown=7; return old+*p;", false},
		{"direct store", params, "B old=*p; a[i]=7; return old+*p;", false},
		{"choice", params, "B *r=i?p:q; B old=*p; *r=7; return old+*p;", false},
		{"join", params, "B old=*p; if(i)*q=7; return old+*p;", false},
		{"call", params, "B old=*p; change(); *q=7; return old+*p;", false},
		{"assembly", params, `B old=*p; __asm__("NOP"); *q=7; return old+*p;`, false},
		{"volatile", "volatile B *restrict p, B *restrict q", body, false},
		{"volatile cast", params, "B old=*(volatile B*)p; *q=7; return old+*(volatile B*)p;", false},
		{"volatile pointer", "B *volatile restrict p, B *restrict q", body, false},
		{"integer conversion", params, "B *r=(B*)(unsigned)p; B old=*r; *q=7; return old+*r;", false},
		{"plain", "B *p, B *q", body, false},
		{"unknown root", "B *restrict p, B *q", body, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `typedef unsigned char B; typedef B *P;
 B a[8], *unknown; volatile B input;
 void change(void){input++;}
 B update(` + tc.params + `, B i){` + tc.body + `}
 void main(void){input=update(a,a+4,input&1);}`
			p := mustParseIR(t, src)
			q := p.ReuseRestrictedLoads()
			if (p != q) != tc.reuse {
				t.Fatalf("reuse=%v, want %v", p != q, tc.reuse)
			}
			if err := q.Verify(); err != nil {
				t.Fatal(err)
			}
			if tc.reuse {
				n := 0
				for _, f := range q.Funcs {
					for _, i := range f.Code {
						if i.Op == OpALoad || i.Op == OpIndLoad {
							n++
						}
					}
				}
				if n != 1 {
					t.Fatalf("got %d loads", n)
				}
			}
		})
	}
}

func TestRestrictDefinition(t *testing.T) {
	const decl = "typedef unsigned char B; "
	const proto = "B update(B *restrict p,B *restrict q,B x)"
	const caller = `; B a[2]; volatile B sink; void main(void){sink=update(a,a+1,sink);}`
	const body = `{B old=*p; *q=x; return old+*p;}`
	plain := strings.ReplaceAll(proto, "restrict", "")
	for _, tc := range []struct {
		proto, def string
		reuse      bool
	}{
		{proto, plain, false}, {plain, proto, true},
	} {
		p, err := ParseUnits(pair(decl+tc.proto+caller, decl+tc.def+body))
		if err != nil {
			t.Fatal(err)
		}
		if (p.ReuseRestrictedLoads() != p) != tc.reuse {
			t.Fatal(tc.def)
		}
	}
}

func TestRestrictAtomic(t *testing.T) {
	p := mustParseIR(t, `typedef unsigned char B;
 _Atomic(B) a; B b; volatile B sink;
 B update(_Atomic(B) *restrict p, B *restrict q) {
  B old=*p; *q=7; return old+*p;
 }
 void main(void){sink=update(&a,&b);}`)
	if p.ReuseRestrictedLoads() != p {
		t.Fatal("reused atomic load")
	}
}

// A full address may point beyond the first page. Read-only restricted
// arguments can designate the same element while a third argument writes.
func TestRestrictFarPointers(t *testing.T) {
	const src = `typedef unsigned char B;
 B a[512], *first=a+300, *second=a+310;
 volatile B result;
 B update(const B *restrict p,const B *restrict q,B *restrict r,B i) {
  B old=p[i];
  r[i]=7;
  return old+p[i]+q[i]+(p==q);
 }
 void main(void){a[301]=13; result=update(first,first,second,1)+a[311];}`
	p, err := ParseUnitsWithModel([]Unit{{Source: []byte(src)}}, nil, MemoryModel{FarPointers: true})
	if err != nil {
		t.Fatal(err)
	}
	q := p.ReuseRestrictedLoads()
	if q == p {
		t.Fatal("missed far pointer reuse")
	}
	m := newMachine(q)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 47 {
		t.Fatal(err, m.mem["result"])
	}
}
