package ir

import (
	"strings"
	"testing"
)

func TestRecordCalls(t *testing.T) {
	const header = `typedef struct {unsigned x; unsigned char y;} Pair;
 Pair next(Pair p);
 Pair join(Pair a,Pair b);
 `
	prog, err := ParseUnits(pair(header+`
 Pair a={7,3};
 unsigned result;
 void main(){
 Pair b=a;
 b.x++;
 Pair c=join(next(a),next(b));
 result=a.x+b.x+c.x+next(c).y;
 }`, header+`
 Pair next(Pair p){p.x++;p.y+=2;return p;}
 Pair join(Pair a,Pair b){return (Pair){a.x+b.x,a.y+b.y};}
 `))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(prog)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 44 {
		t.Fatal(err, m.mem)
	}
}

func TestRecordCopies(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 typedef struct {unsigned a:4,b:5; unsigned __int24 x;} S;
 S v[2]; int result;
 S change(S s){S *p=&s; p->b++;return *p;}
 void assign(S *p,const S *q){*p=*q;}
 void main(){
 int i=0;
 v[i++]=(S){9,19,123};
 v[1]=v[0];
 S a=change(v[1]);
 assign(&v[1],&a);
 a=a;
 result=i+a.a+v[1].b+v[0].b+v[1].x;
 }`))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 172 {
		t.Fatal(err, m.mem, m.arrays)
	}
}

func TestRecordErrors(t *testing.T) {
	for _, src := range []string{
		"A f(" + strings.Repeat("int,", 127) + "int);void main(){}",
		"A main(){return a;}",
		"void main(){a=b;}",
		"void main(){a=3;}",
		"void main(){A x=b;}",
		"A f(){return b;} void main(){}",
		"A f(){return;}void main(){}",
		"void f(A a){}void main(){f(b);}",
		"void f(const A a){a.x=1;}void main(){}",
		"void main(){const A c=a;c=a;}",
		"void f(const A *p){*p=a;}void main(){}",
		"void main(){A v[2];a=v;}",
		"A f(){return a;}void main(){int x=f();}",
		"void main(){A *p=&a;a=p;}",
	} {
		if _, err := Parse([]byte("typedef struct{int x;} A;typedef struct{int x;} B;A a;B b;" + src)); err == nil {
			t.Error(src)
		}
	}
}

func TestRecordChoice(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 typedef union {unsigned char lo; unsigned long w;} U;
 int calls; unsigned long result;
 U choose(int b,U x,U y){calls++;return b?x:y;}
 void main(){
 U a,b;
 a.w=0x12345678UL;b.w=0x87654321UL;
 a=choose(0,a,b);
 b.lo=0;
 result=a.w+sizeof(choose(1,a,b))+sizeof(choose(1,a,b).lo);
 }`))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 0x87654326 || m.mem["calls"] != 1 {
		t.Fatal(err, m.mem)
	}
}

func TestRecordIndexedPointer(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 typedef struct {int x;} S;
 int result;
 void move(S *p){p[1]=p[0];}
 void main(){
 S a[2]={{11},{22}};
 S *p=a;
 move(p);
 p[0]=(S){3};
 result=a[1].x+a[0].x;
 }`))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 14 {
		t.Fatal(err, m.mem)
	}
}

func TestRecordArgumentSnapshot(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 typedef struct {int x;} S;
 S original={3};
 int result;
 int replace(){original.x=10;return 2;}
 S combine(S *p,S copy,int n){
 copy.x+=p->x+n;
 return copy;
 }
 void main(){
 S r=combine(&original,original,replace());
 result=r.x+original.x;
 }`))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 25 {
		t.Fatal(err, m.mem)
	}
}
