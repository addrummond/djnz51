package mcs51

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/target"
)

func TestCompositeSelections(t *testing.T) {
	for name, body := range map[string]string{
		"literalTable": `struct P {int v[2];}; int test(int n){struct P *p=&(struct P){.v[1]=n};return p->v[1]+1;}`,
		"unionCallback": `typedef int (*Op)(int); int inc(int n){return n+1;}
 union Handler {Op fn;int value;}; struct S {union Handler h;};
 int test(int n){struct S s={.h.fn=inc};struct S copy=s;return copy.h.fn(n);}`,
		"qualifiedRows":   `typedef int Row[2];int test(int n){Row a[2]={{0,n},{0,0}}; Row *const p=a; Row *const *q=&p;return (*q)[0][1]+1;}`,
		"genericPointer":  `struct S{int x;};int test(int n){struct S s={n};struct S *p=&s;return _Generic(&p,struct S **:(*(&p))->x,default:0)+1;}`,
		"vlaGeneric":      `int get(int n,int a[][n]){return _Generic(a[0][0],int:a[1][0]+1,default:0);} int test(int n){int a[2][2]={{0,0},{n,0}};return get(2,a);}`,
		"nestedInit":      `struct S{struct {int v[2];} rows[2];}; int test(int n){struct S s={.rows[1].v[0]=n,.rows[0].v[1]=1};return s.rows[1].v[0]+s.rows[0].v[1];}`,
		"recordRow":       `typedef struct {unsigned char n;} S; S a[2][2];unsigned char test(unsigned char x){S (*p)[2]=a;p[1][0].n=x;return a[1][0].n+1;}`,
		"named":           `struct S{union{struct P{int x,y;} p;unsigned char a[4];};};int test(int x){struct S s={.p={x,1}};return s.p.x+s.p.y;}`,
		"callbackMatrix":  `typedef int (*Op)(int);int inc(int n){return n+1;}int dec(int n){return n-1;} Op t[2][2]={{dec,inc},{inc,dec}}; int test(int x){return t[x&1][1-(x&1)](x);}`,
		"callbackMember":  `typedef int (*Op)(int);int inc(int n){return n+1;} struct S{Op f;};struct S t[2]={{inc},{inc}};int test(int x){return t[1].f(x);}`,
		"callbackReturn":  `typedef int **(*Op)(void);int a;int *p=&a;int **get(void){return &p;}Op t=get;int test(int x){**t()=x;return a+1;}`,
		"roundTrip":       `int inc(int n){return n+1;}int test(int x){return ((int(*)(int))(void(*)(void))inc)(x);}`,
		"slots":           `int a;int *p=&a;int test(int x){void *v=&p;int **q=(int **)v;**q=x;return a+1;}`,
		"address":         `int a[4];int *p=&a[3]-2;int (*r)[2]=(int (*)[2])a;int test(int x){r[0][1]=x;return *p+(p-a);}`,
		"genericRecord":   `struct S{int x;};int test(int x){struct S a={x};return _Generic(x,int:a).x+1;}`,
		"rowParameter":    `struct S{int x;};struct S a[2][2];int g(struct S p[][2]){return p[1][1].x;}int test(int x){a[1][1].x=x;return g(a)+1;}`,
		"unionArray":      `union S{int x;char c;};union S a[2]={{1},{2}};int test(int x){a[1].x=x;return a[1].x+1;}`,
		"boolArray":       `_Bool a[3];int test(int x){a[2]=x+2;return a[2]+x;}`,
		"deep":            `int m[2][2];int g(int (***p)[2]){return (**p)[1][0];}int test(int x){int (*r)[2]=m;int (**p)[2]=&r;m[1][0]=x;return g(&p)+1;}`,
		"erased":          `typedef void (*Raw)(void);typedef int (*Op)(int);typedef int (*Get)(void);int inc(int n){return n+1;} int zero(void){return 0;} Raw t[2]={(Raw)inc,(Raw)zero};int test(int n){return ((Op)t[0])(n)+((Get)t[1])();}`,
		"deepSlot":        `typedef int (*Op)(int);int inc(int n){return n+1;}int dec(int n){return n-1;}Op f=dec;Op *p=&f;Op **q=&p;int test(int x){**q=inc;return (**q)(x);}`,
		"callbackRows":    `typedef int (*Op)(int);int inc(int n){return n+1;}int dec(int n){return n-1;}Op t[2][2]={{dec,inc},{inc,dec}};int use(Op m[][2],int n){return m[1][0](n);}int test(int n){Op (*p)[2]=t;return use(p,n);}`,
		"memberMatrix":    `typedef int (*Op)(int);int inc(int n){return n+1;}int dec(int n){return n-1;}struct Table{int pad;Op ops[2][2];};struct Table tab={0,{{dec,inc},{inc,dec}}};int test(int n){struct Table *p=&tab;return p->ops[n&1][1-(n&1)](n);}`,
		"qualifiedResult": `typedef const int (*Op)(int);const int inc(int n){return n+1;}Op f=inc;int test(int n){return f(n);}`,
		"atomicDouble":    `_Atomic(int) a;int get(_Atomic(int) **p){return **p;}int test(int n){_Atomic(int) *p=&a;_Atomic(int) **q=&p;**q=n;return get(q)+1;}`,
		"slotMatrix":      `typedef int (*Op)(int);int inc(int n){return n+1;}int dec(int n){return n-1;}Op f=inc,g=dec;Op *m[2][2]={{&g,&g},{&f,&g}};int get(Op *a[][2],int n){return (*a[1][0])(n);}int test(int n){return get(m,n);}`,
		"slotArray":       `typedef int (*Op)(int);int inc(int n){return n+1;}int dec(int n){return n-1;}Op t[2]={dec,inc};Op *slots[2]={&t[0],&t[1]};int test(int x){return (*slots[1])(x);}`,
		"slotReturn":      `typedef int (*Op)(int);int inc(int n){return n+1;}Op p=inc;Op *get(void){return &p;}int test(int x){return (*get())(x);}`,
		"nestedAnon":      `struct Inner{union{int *p; unsigned char b[4];};};struct Outer{struct Inner i; int n;};int test(int x){struct Outer s={.i.p=&x,.n=1};return *s.i.p+s.n;}`,
		"generic": `#define APPLY(x) _Generic((x),unsigned char:inc,int[3]:inc,default:inc)(x)
unsigned char inc(unsigned char x){return x+1;}
unsigned char test(unsigned char n){_Generic(sample,int:n,default:n)=APPLY(n);return _Generic(sample, unsigned char:n,default:test(sample));}`,
		"cast": `typedef void (*Raw)(void);typedef unsigned char (*Op)(unsigned char);
unsigned char inc(unsigned char x){return x+1;}
Raw raw=(Raw)inc;
unsigned char test(unsigned char n){Op f=(Op)raw;return f(n);}`,
		"union": `struct S {unsigned char a;union {unsigned char *p;unsigned char bytes[4];};unsigned char b;};
unsigned char test(unsigned char n){struct S s={.a=1,.p=&n,.b=2};struct S q=s;return *q.p+q.b-q.a;}`,
	} {
		t.Run(name, func(t *testing.T) {
			src := "volatile unsigned char command,sample,response;\n" + body + `
void main(void){for(;;){if(command==3)for(;;){}response=test(sample);}}`
			path := filepath.Join(t.TempDir(), "test.c")
			if err := os.WriteFile(path, []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			units, err := preprocess([]string{path}, nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			src = string(units[0].Source)
			for _, device := range []string{"efm8lb12f32e", "efm8lb12f64e"} {
				dev, err := target.Parse(device)
				if err != nil {
					t.Fatal(err)
				}
				out, err := (buildCache{}).measure(units, Options{Target: dev})
				if err != nil {
					t.Fatal(err)
				}
				runStorage(t, src, out, []byte{0, 5, 252}, []byte{1, 6, 253})
			}
		})
	}
}

// Keep the value and operation fixed while varying how the expression
// obtains its type. Compile through the driver for the target's va_list.
func TestProjectedTypes(t *testing.T) {
	for name, body := range map[string]string{
		"identifierList": `int get(int,int,int);
 int get(a,b,c) register int c; unsigned char b,a;{return a-b+c+sizeof a;}
 int test(int n){return get(n+256,2,42);}`,
		"oldFloat": `int get(double,int);int get(x,y) float x; _Bool y;{return (int)x+sizeof x+y;}
 int test(int n){return get(36.0+n,256);}`,
		"oldCallback": `int get(x) signed char x; {return x+43;}
 int test(int n){int (*fp)(int)=get;return fp(n-2);}`,
		"oldForward":   `int get();int test(int n){int a=41;return get(&a,n);}int get(a,n) int *a;int n;{return *a+n;}`,
		"oldAggregate": `struct S{int x;};int get();int test(int n){struct S s={41};return get(s,n);}int get(s,n) struct S s;int n;{return s.x+n;}`,
		"tentative":    `int a[][2];int b[];extern int b[4];int test(int n){a[0][n]=40;b[3]=2;return a[0][1]+b[3];}`,
		"oldRow": `int get(a,n)int n;int a[][n];{return a[1][1];}
 int test(int n){int a[2][2]={{0,0},{0,42}};return get(a,n+1);}`,
		"oldArray": `int get(a,n) int a[];short n;{return a[n];}
 int test(int n){int a[2]={0,42};return get(a,n);}`,
		"copySelector": `#include <string.h>
 typedef int (*Op)(int);
 int inc(int x){return x+1;} int dec(int x){return x-1;}
 Op src=inc,dst=dec;
 int test(int n){memcpy(&dst,&src,sizeof src);return dst(40+n);}`,
		"variadicStride": `int get(int n,...){va_list ap;va_start(ap,n);
 int x=va_arg(ap,int (*)[n])[1][1];va_end(ap);return x;}
 int test(int n){int a[2][2]={{0,0},{0,42}};return get(n+1,a);}`,
		"dependentBound": `int get(int n,int (*p)[n],int (*q)[sizeof *p]){return q[1][2];}
 int test(int n){int a[2];int b[2][4];b[1][2]=42;return get(n+1,&a,b);}`,
		"nestedStride": `int get(int, int (*(*)[*])[*][*]);
 int get(int n, int (*(*p)[n])[n][n]){return (*p)[1][0][1][1];}
 int test(int n){int a[2][2];int (*b[2])[2][2];a[1][1]=42;b[1]=&a;return get(n+1,&b);}`,
		"nestedWidths": `int get(int n,int m,int (*(*p)[n])[m]){return (*p)[1][1][2]+sizeof (*p)[1][1];}
 int test(int n){int a[2][3];int (*b[2])[3];a[1][2]=36;b[1]=a;return get(n+1,n+2,&b);}`,
		"nestedPointer": `int f(int n,...){va_list a;va_start(a,n);int **p=va_arg(a,int **);va_end(a);return **p+n;}
 int test(int n){int x=41,*p=&x;return f(n,&p);}`,
		"rowPointer": `int f(int n,...){va_list a;va_start(a,n);int (*p)[2]=va_arg(a,int (*)[2]);va_end(a);return (*p)[1]+n;}
 int test(int n){int x[2]={0,41};return f(n,&x);}`,
		"typedefRow": `typedef int Row[2];typedef Row *Ptr;
 int f(int n,...){va_list a;va_start(a,n);Ptr p=va_arg(a,Ptr);va_end(a);return p[0][1]+n;}
 int test(int n){Row x={0,41};return f(n,&x);}`,
		"atomicParameter": `_Atomic int a[2][3];int get(_Atomic int p[][3]){p[1][1]=41;return p[1][1];}
 int test(int n){return get(a)+n;}`,
		"atomicPointer": `_Atomic int a[2][3];int test(int n){_Atomic int (*p)[3]=a;p[1][1]=41;return p[1][1]+n;}`,
		"atomicCallback": `typedef int (*Fn)(int);
 int inc(int n){return n+1;} int dec(int n){return n-1;}
 _Atomic(Fn) hook=inc;
 int test(int n){
    Fn expected=dec;
    if(atomic_compare_exchange_strong(&hook,&expected,dec))return 0;
    if(!atomic_compare_exchange_strong(&hook,&expected,dec))return 0;
    return expected(20)+hook(21+n);
 }`,
		"atomicCallbackAddress": `typedef int (*Fn)(int);
 int inc(int n){return n+1;} int dec(int n){return n-1;}
 struct S{_Alignas(0) _Atomic(Fn) hook;} s;
 int run(_Atomic(Fn)*p,int n){
    atomic_store_explicit(p,inc,memory_order_release);
    Fn old=atomic_exchange(p,dec);
    return old(20)+atomic_load(p)(21+n);
 }
 int test(int n){return run(&s.hook,n);}`,
		"atomicCallbackSlot": `typedef int (*Fn)(int);
 int inc(int n){return n+1;} int dec(int n){return n-1;}
 Fn a=inc,b=dec;_Atomic(Fn*) slot;
 int test(int n){atomic_init(&slot,&a);Fn *old=atomic_exchange(&slot,&b);
 return (*old)(20)+(*atomic_load(&slot))(21+n);}`,
		"atomicCallbackArray": `int inc(int x){return x+1;}
 int (*_Atomic hooks[2])(int);
 int test(int n){atomic_init(&hooks[n],inc);return atomic_load(&hooks[1])(41);}`,
		"tentativeRecord": `struct S s; struct S *ptr=&s;
 struct S *address(void){return &s;} struct S{int x;};
 int test(int n){address()->x=41;return ptr->x+n;}`,
		"tentativeBlock": `struct S s;struct S *p=&s;struct S{int x[2];};
 int test(int n){s.x[n]=42;return p->x[1];}`,
		"tentativeUnion": `union U u;union U{int x;char c;};union U u={41};
 int test(int n){return u.x+n;}`,
		"volatileRecord": `struct S{int a[2];};int get(const volatile struct S s){return s.a[1];}
 int test(int n){struct S s={{0,41}};return get(s)+n;}`,
		"volatileUnion": `union U{int x;char c;};int get(volatile union U u){return ++u.x;}
 int test(int n){union U u={40};return get(u)+n;}`,
		// The buffers supply tail storage beyond the fixed prefix. Check offsets
		// independently of the member expression used for the write.
		"flexiblePointers": `struct S{int n;int *items[];};
 unsigned char buf[16];
 int get(struct S *s,int i){return *s->items[i];}
 int test(int n){struct S *s=(struct S*)buf;int x=42;s->items[n]=&x;
 return (unsigned char*)&s->items[1]==buf+sizeof(int)+sizeof(int*)?get(s,1):0;}`,
		"flexibleRecords": `struct T{int x;char c;};struct S{int n;struct T items[];};
 unsigned char buf[16];
 int get(struct S *s,int i){return s->items[i].x+s->items[0].c;}
 int test(int n){struct S *s=(struct S*)buf;s->items[0].c=1;s->items[n].x=41;
 return buf[5]==41?get(s,1):0;}`,
		"flexibleRows": `struct S{int n;int a[][3];};unsigned char buf[16];
 int get(struct S *s,int n){return s->a[n][2];}
 int test(int n){struct S *s=(struct S*)buf;s->a[n][2]=42;return buf[12]==42?get(s,1):0;}`,
		"flexibleCallbacks": `typedef int (*Fn)(int);struct S{int n;Fn a[];};unsigned char buf[16];
 int inc(int n){return n+1;}int get(struct S *s){return s->a[1](41);}
 int test(int n){struct S *s=(struct S*)buf;s->a[n]=inc;return get(s);}`,
		"atomicMember": `struct A{int x,y;};struct S{_Atomic(struct A) a;};struct S s;
 int test(int n){struct A a={14,27};s.a=a;struct A b=s.a;return b.x+b.y+n;}`,
		"atomicExchange": `struct A{int x,y;};struct S{_Atomic(struct A) a;};struct S s;
 int test(int n){struct A a={15,27},b={14,12};atomic_store(&s.a,a);
 struct A c=atomic_exchange(&s.a,b);struct A d=atomic_load(&s.a);return c.y+d.x+n;}`,
	} {
		t.Run(name, func(t *testing.T) {
			src := "#include <stdarg.h>\n#include <stdatomic.h>\n" + body + `
 volatile unsigned char input=1,output;
 void main(void){output=test(input);}`
			path := filepath.Join(t.TempDir(), "types.c")
			if err := os.WriteFile(path, []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			for _, device := range []string{"efm8lb12f32e", "efm8lb12f64e"} {
				dev, err := target.Parse(device)
				if err != nil {
					t.Fatal(err)
				}
				out, err := CompileFilesWithOptions([]string{path}, nil, nil, Options{Target: dev})
				if err != nil {
					t.Fatal(err)
				}
				m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
				m.start()
				m.until("@halt")
				if v := m.read("output"); v != 42 {
					t.Errorf("%s: got %d, want 42", device, v)
				}
			}
		})
	}
}

func TestForwardRecordAddressLinkage(t *testing.T) {
	dir := t.TempDir()
	declarations := filepath.Join(dir, "declarations.c")
	definition := filepath.Join(dir, "definition.c")
	for path, source := range map[string]string{
		declarations: `extern struct S s;
 struct S *p=&s;
 struct S *address(void){return &s;}`,
		definition: `struct S s;
 struct S {int x;};
 extern struct S *p;
 struct S *address(void);
 volatile int output;
 void main(void){address()->x=42;output=p->x;}`,
	} {
		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, files := range [][]string{{declarations, definition}, {definition, declarations}} {
		out, err := CompileFilesWithOptions(files, nil, nil, Options{})
		if err != nil {
			t.Fatal(err)
		}
		m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
		m.start()
		m.until("@halt")
		if got := m.read("output"); got != 42 {
			t.Fatalf("%v: got %d, want 42", files, got)
		}
	}
}
