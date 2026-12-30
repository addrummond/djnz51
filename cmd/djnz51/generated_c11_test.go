package main

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Each seed generates one valid translation unit and a constraint violation
// in the same context. A compiler crash or tool failure is never a rejection.
func TestGeneratedC11(t *testing.T) {
	count := 96
	if s := os.Getenv("DJNZ51_C11_CASES"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			t.Fatalf("invalid DJNZ51_C11_CASES %q", s)
		}
		count = n
	}
	for seed := range count {
		valid, bad := generateC11(seed)
		for k, src := range []string{valid, bad} {
			t.Run(fmt.Sprintf("seed_%d/%s", seed, []string{"valid", "invalid"}[k]), func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, "probe.c")
				if err := os.WriteFile(path, []byte(src), 0600); err != nil {
					t.Fatal(err)
				}
				if os.Getenv("DJNZ51_TEST_CLANG") == "1" {
					cmd := exec.Command("clang", "-target", "msp430", "-ffreestanding", "-funsigned-char", "-std=c11", "-pedantic-errors", "-Wno-strict-prototypes", "-fsyntax-only", path)
					output, err := cmd.CombinedOutput()
					if (err == nil) != (k == 0) || err != nil && !strings.Contains(string(output), "probe.c:") {
						t.Fatalf("generator disagrees with clang: %v %s\n%s", err, output, src)
					}
				}
				err := runDevice([]string{"-o", filepath.Join(dir, "probe.hex"), path})
				if (err == nil) != (k == 0) || err != nil && !strings.Contains(err.Error(), "probe.c:") {
					t.Fatalf("unexpected djnz51 classification: %v\n%s", err, src)
				}
			})
		}
	}
}

func generateC11(seed int) (string, string) {
	r := rand.New(rand.NewSource(int64(seed)))
	pick := func(options ...string) string { return options[r.Intn(len(options))] }
	typ := pick("unsigned char", "int", "unsigned int", "long")
	n := 2 + r.Intn(5)
	idx := fmt.Sprintf("i%%%d", n)
	declaration := fmt.Sprintf("typedef %s T; volatile unsigned char input; volatile T out;\n", typ)
	var setup, ok, bad string
	switch seed % 23 {
	case 0:
		declaration += fmt.Sprintf("T a[%d],b[%d];", n, n)
		ptr := pick("a", "&a[0]", "(i?b:a)")
		for range 1 + r.Intn(3) {
			ptr = "(i&1?" + ptr + ":" + pick("a", "b", "&b[0]") + ")"
		}
		lhs := pick("*("+ptr+"+"+idx+")", ptr+"["+idx+"]")
		ok = pick(lhs+"=3;", lhs+"+=1;", "("+lhs+")++;") + "out=" + lhs + ";"
		bad = pick("(i?a[0]:b[0])=1;", "*(i?a:b)++;")
	case 1:
		declaration += "static const T limit=7; volatile T port;"
		setup = "volatile T *p=&port; const volatile T *q=p;"
		ok = pick("*p=limit;", "p[0]+=limit;") + "out=*q;"
		bad = pick("*q=limit;", "limit++;", "T *lost=p;", "p=q;")
	case 2:
		declaration += fmt.Sprintf("struct S {T tag; T v[%d];}; struct S a={2,{3,4}};", n)
		setup = "struct S b=a,c;"
		ok = "c=b=a; (c.v[" + idx + "])++; out=c.v[" + idx + "]+sizeof(c.v);"
		bad = pick("c.v=a.v;", "b.missing=1;", "b.v[0]=a;")
	case 3:
		declaration += "T a=2,b=3; T *slots[]={&a,&b}; T *p=&a;"
		ok = "p=slots[i&1]; *p+=i; out=*p;"
		bad = pick("p=1;", "p=&slots[0];", "*p=slots;")
	case 4:
		declaration += "T f(T x){return x+1;} struct D{T (*op)(T);}; struct D d={f};"
		setup = "struct D local=d;"
		ok = "local.op=f; out=" + pick("local", "d") + ".op(i);"
		bad = pick("local.op=3;", "out=d.op();", "out=local.op(i,i);")
	case 5:
		declaration += "union U{unsigned int n;unsigned char b[2];}; struct S{union U u;T tag;};"
		setup = "struct S s={{.n=7},2};"
		ok = "s.u.b[i&1]=i; out=s.u.n+s.tag;"
		bad = pick("s.u.n=s;", "s.u.b=0;", "s.u.missing=1;")
	case 6:
		declaration += "T a,b; T *pick(unsigned i){return i?&a:&b;}"
		lhs := pick("*(i?&a:&b)", "*(pick(i))", "(a)", "(*p)", "*(i?p:&b)")
		setup = "T *p=&a;"
		ok = pick("++"+lhs+";", lhs+"+=1;", "("+lhs+")++;") + "out=" + lhs + ";"
		bad = pick("*(i?&a:&out)=p;", "(i?*p:b)=2;", "*(i?&a:&b)=&a;")
	case 7:
		declaration += "struct S{T n;};struct S a,b;struct S *p=&a;"
		lhs := pick("(i?&a:&b)->n", "(*p).n", "p->n", "(a.n)")
		ok = lhs + "+=i;out=" + lhs + ";"
		bad = pick("(i?a:b).n=2;", "p->missing=0;", "p->n=p;")
	case 8:
		declaration += fmt.Sprintf("T v[%d]; T *base=&v[%d];", n, r.Intn(n))

		ok = pick("*base=i;", "base=v; base["+idx+"]=i;") + "out=*base;"
		bad = pick("T *ptr=&base;", "static T *q=&i;", "base=17;")
	case 9:
		declaration += "struct A{T x;};struct B{struct A a;T y;};struct B b;"
		setup = "struct A a={2};"
		ok = "b.a=a;struct A c=b.a;out=c.x;"
		bad = pick("b.a.x=b;", "a=b;", "b.a=1;")
	case 10:
		declaration += fmt.Sprintf("T a[2][%d]; T get(T (*r)[%d]){return r[1][0];}", n, n)
		setup = fmt.Sprintf("T (*p)[%d]=a;", n)
		ok = "p[1][" + idx + "]=i;out=get(p)+sizeof *p;"
		bad = fmt.Sprintf("T (*wrong)[%d]=a;", n+1)
	case 11:
		declaration += fmt.Sprintf("struct P{T x;};struct R{char name[4];T m[2][%d];struct P v[2];};", n)
		setup = "struct R r={.name=\"abc\",.m[1][0]=3,.v[1].x=4};"
		ok = "out=r.v[i&1].x+r.m[1][" + idx + "]+r.name[0];"
		bad = pick("r.v[0]=i;", "struct R s={.name=\"abcde\"};", "r.v[0].bad=0;")
	case 12:
		declaration += "typedef T (*Op)(T);T inc(T x){return x+1;} Op f(void){return inc;}"
		setup = "Op ops[2]={inc,0};"
		ok = "ops[i&1]=f();out=ops[i&1](i);"
		bad = pick("ops[i&1]=42;", "ops[0]=f;", "ops[0]();")
	case 13:
		declaration += "struct P{T x;};struct P a=(struct P){1};struct P b;"
		ok = pick("out=(i?a:b).x;", "out=(b=a).x;")
		bad = pick("(i?a:b).x=1;", "(b=a).x=1;")
	case 14:
		declaration += "T obj;"
		setup = "unsigned char *p=(unsigned char *)&obj;"
		ok = pick("out=*p;", "unsigned int addr=(unsigned int)p;out=*(T *)addr;")
		bad = pick("p=&obj;", "T *q=p;")
		if typ == "unsigned char" {
			bad = "int *q=p;"
		}
	case 15:
		depth := 3 + r.Intn(4)
		declaration += "T x;typedef T *Ptr;"
		setup = "Ptr p1=&x;"
		for j := 2; j <= depth; j++ {
			setup += fmt.Sprintf("T %sp%d=&p%d;", strings.Repeat("*", j), j, j-1)
		}
		name := fmt.Sprintf("p%d", depth)
		lhs := strings.Repeat("*", depth) + name
		ok = lhs + "=i;out=" + pick(lhs, name+strings.Repeat("[0]", depth)) + ";"
		bad = pick("T *bad="+name+";", "*"+lhs+"=0;")
	case 16:
		declaration += "typedef T *Ptr;struct R{Ptr p;};T x;Ptr base=&x;Ptr *slot=&base;"
		setup = "struct R a={base};"
		ok = pick("**slot=i;out=*a.p;", "*a.p=i;out=**slot;")
		bad = pick("a.p=slot;", "slot=&x;")
	case 17:
		declaration += "typedef T (*Op)(T); T inc(T x){return x+1;} T dec(T x){return x-1;} void replace(Op *slot,Op f){*slot=f;}"
		setup = "Op ops[2]={inc,dec};Op *p=&ops[i&1];"
		ok = "replace(p," + pick("inc", "dec") + ");out=(*p)(i);"
		bad = pick("p(i);", "replace(p,replace);", "*p=42;")
	case 18:
		declaration += "typedef T *Ptr; T x; Ptr p=&x;"
		setup := pick("T *const *q=&p;", "const Ptr *q=&p;")
		ok = setup + "**q=i;out=x;"
		bad = setup + pick("*q=0;", "T **a=q;")
	case 19:
		declaration += "T m[2][3]; T (*rows[2])[3]={m,m+1};"
		setup = "T (*p)[3]=rows[i&1];"
		ok = pick("out=p[0][1];", "out=rows[i&1][0][2];")
		bad = pick("T (*q)[4]=p;", "T (*q)[2]=rows[0];")
	case 20:
		declaration += "typedef struct {T x;} V; V copy(V v){return v;}"
		setup = "V (*fn)(V)=copy;V a={i};"
		ok = pick("V b=fn(a);out=b.x;", "out=fn(a).x;")
		bad = pick("fn(i);", "fn=&main;")
	case 21:
		declaration += "T m[2][3]; T (*rows[2])[3]={m,m+1};"
		setup = "T (*(*q)[2])[3]=&rows;"
		ok = pick("out=q[0][i&1][0][1];", "out=sizeof q[0][0][0];")
		bad = pick("T (*(*x)[2])[4]=&rows;", "T (*(*x)[3])[3]=&rows;")
	case 22:
		declaration += "T m[2][3]; T (*get(void))[3]{return m;}"
		setup = "T (*(*fn)(void))[3]=get;"
		ok = pick("T (*row)[3]=fn();out=row[0][i%3];", "out=sizeof(T (*(*)(void))[3]);")
		bad = pick("T (*row)[4]=fn();", "T (*(*other)(void))[2]=get;")
	}
	src := declaration + "\nvoid main(void){unsigned i=input;" + setup
	return src + ok + "}\n", src + bad + "}\n"
}
