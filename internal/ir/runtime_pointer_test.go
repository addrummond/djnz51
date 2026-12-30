package ir

import "testing"

func TestRuntimePointerFlow(t *testing.T) {
	prog, err := ParseUnits(pair(`
 unsigned result;
 unsigned *select(int flag,unsigned *x,unsigned *y){return flag?x:y;}
 void move(unsigned *a,unsigned *b);
 unsigned values[3]={10,20,30};
 void main(){
 unsigned local=7;
 unsigned *p=select(1,values+1,&local);
 void *v=p;
 unsigned *q=(unsigned *)v;
 move(q,&local);
 result=local+values[1];
 }`, `
 void swap(unsigned *a,unsigned *b){unsigned x=*a;*a=*b;*b=x;}
 void move(unsigned *a,unsigned *b){ swap(a,b); *a+=1; }
 `))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(prog)
	if _, err = m.run("main"); err != nil || m.mem["result"] != 28 || m.arrays["values"][2] != 8 {
		t.Fatal(m.mem, m.arrays, err)
	}
	for _, f := range prog.Funcs {
		if (f.Name == "move" || f.Name == "swap") && (f.Params[0] != Uint || f.Params[1] != Byte) {
			t.Fatal(f.Name, f.Params)
		}
	}
}

func TestRuntimePointerOps(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 int a[3]={6,7,8};
 int out;
 int f(int *p){int x=*p++;p+=1;--p;return x+p[-1]+*p;}
 void main(){
 int *p=a;
 ++p;
 *p++=13;
 p-=2;
 out=f(p);
 }`))
	if _, err := m.run("main"); err != nil || m.mem["out"] != 25 {
		t.Fatal(err, m.mem, m.arrays)
	}
}

func TestRuntimePointerDiagnostics(t *testing.T) {
	for _, body := range []string{
		"int m[2][3];int (*p)[3]=m;int *q=p;",
		"int m[2][3];int (*p)[2]=m;",
		"void *p=a; *p=3;", "void *p=a; ++p;", "void *p=a;p+=2;", "int *p=a;unsigned *q=p;",
		"const void *p=a;int *q=p;", "const void *p=text;char *q=p;", "char *p=text;", "const int *p=a;*p=4;",
		"void *p=1;", "int *p=a;int x=p;", "void *p=text;", "int *p=a;char *q=p;",
	} {
		if _, err := Parse([]byte("int a[3]; const char text[]={1};void main(){" + body + "}")); err == nil {
			t.Error(body)
		}
	}
}

func TestRuntimeRecordAddress(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 typedef struct { unsigned char id; signed int x; unsigned a:3,b:5; } S;
 S records[3]={{1,7,3,17},{2,8,0,5},{3,9,0,12}};
 S global;
 int result;
 int read(const S *p){return p->x+p->id+p->b;}
 void update(void *arg){S *p=arg;p->x+=3;p->a=7;}
 void add(int *x){*x+=11;}
 void main(){
 S local={4,11,2,12};
 S *p=&records[0];
 ++p;
 update(p);
 add(&records[1].x);
 result=read(p)+p->a;
 p[1].x=-1;
 result+=records[2].x;
 update(&local);
 add(&local.x);
 result+=read(&local);
 global.id=8;update(&global);
 result+=global.x;
 }`))
	if _, err := m.run("main"); err != nil || m.mem["result"] != (22+2+5+7)-1+25+4+12+3 {
		t.Fatal(err, m.mem, m.arrays)
	}
}

func TestRuntimeRecordDiagnostics(t *testing.T) {
	for _, body := range []string{"S *p=&x;", "S *p=&s;int *q=p;", "const S *p=&s;p->x=1;", "unsigned *p=&s.b;", "const S *p=&s;void *v=p;", "S *p=&s;char *q=&s.x;"} {
		if _, err := Parse([]byte("typedef struct {int x;unsigned b:1;} S; S s; int x; void main(){" + body + "}")); err == nil {
			t.Error(body)
		}
	}
}

func TestPointerConditions(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 unsigned __int24 a[4]={11,12,13,14};
 int result;
 int distance(unsigned __int24 *p,const unsigned __int24 *q) {
 if(!p || q==0)return -9;
 if(p<q) return q-p;
 return p-q;
 }
 void set(void *arg) { *(unsigned __int24 *)arg=41; }
 void main(){
 unsigned __int24 *p=0;
 if(!p)result=distance(p,a);
 p=&a[1];
 if(p && p!=0)result+=distance(p,a+3);
 if(p==&a[1]) result+=distance(a+3,p);
 *(p+1) += 3;
 set(p);
 result+=*(p+1)+*p;
 }`))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 52 {
		t.Fatal(err, m.mem, m.arrays)
	}
}

func TestRecordPointerInterrupts(t *testing.T) {
	const body = `struct S{int a;int b;}; struct S s;
 void change(void *arg){struct S *p=arg;p->b++;}
 int result;void main(){change(&s);}
 `
	_, err := ParseUnitsWithInterrupts([]Unit{{Source: []byte(body + "void tick(){result=s.b;}")}}, map[int]string{1: "tick"})
	if err == nil {
		t.Fatal("accepted nonvolatile shared indirect write")
	}
	p := mustParseIR(t, body+"[[djnz51::interrupt(1)]] void tick() {result=s.b;}")
	for _, g := range p.Globals {
		if g.Name == "s.b" && !g.Volatile {
			t.Fatal(g)
		}
	}
}

func TestPointerInitializers(t *testing.T) {
	const head = "typedef struct {unsigned *p;} S; unsigned a[2]={11,17}; "
	m := newMachine(mustParseIR(t, head+`
 unsigned result;
 void main(){ S s={.p=a+1}; result=*s.p; }
 `))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 17 {
		t.Fatal(err, m.mem)
	}
	for _, src := range []string{"S s={1}; void main(){}", "void main(){S s={1};}", "unsigned *v[2]={1};void main(){}", "void main(){unsigned *v[2]={1};}"} {
		if _, err := Parse([]byte(head + src)); err == nil {
			t.Error(src)
		}
	}
}

func TestPointerSlots(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 int *table[2]={0,0};
 int first(int a[static restrict 1]) {return a[0];}
 void select(int **q, int *v[static 2],int i){*q=v[i]; **q+=1;}
 int result;
 void main(void){
 int a=2,b=12;
 int *v[]={&a,&b};
 int *p=&a;
 int **q=&p;
 table[0]=p;
 table[1]=v[1];
 select(q,table,1);
 result=first(p)+**q+*v[0]+sizeof v;
 }`))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 32 {
		t.Fatal(err, m.mem)
	}
	for _, src := range []string{
		"void main(){long *p; int **q=&p;}",
		"void main(){int *p; const int **q=&p;}",
		"void main(){const int *p; const int **q=&p; **q=3;}",
		"void main(){int *p; int **q=&p; *q=2;}",
		"void main(){int *a[2];int **p=a;int *q=p;}",
		"void main(){int *p; int **q=&p; int v=**p;}",
		"int first(int a[static 0]);void main(){}",
		"int first(int a[static]);void main(){}",
		"int f(int **p);int f(int *p);void main(){}",
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

func TestPointerDisplacements(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 int result;
 void main(void) {
    unsigned __int24 a[5];
    unsigned __int24 *p=a+2;
    int one=p-a-1, two=p+1-(a+1), three=(p+1)-a;
    int negative=(a+1)-p;
    result=one+10*two+100*three+negative;
 }`))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 320 {
		t.Fatal(err, m.mem)
	}
}
