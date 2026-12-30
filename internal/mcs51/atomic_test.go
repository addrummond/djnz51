package mcs51

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
)

func atomicSource(t *testing.T, src string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "atomic.c")
	if err := os.WriteFile(path, []byte("#include <stdatomic.h>\n"+src), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := cpp.Process(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAtomicOperations(t *testing.T) {
	for _, tc := range []struct {
		name, decl, body string
		want             []byte
	}{
		{"recordarg", "struct S {unsigned int a;char b;};_Atomic(struct S) v; unsigned int read(_Atomic(struct S)*p){struct S y=atomic_load(p);return y.a+y.b;}", `
struct S r={sample,4}; v=r; response=read(&v);
`, []byte{4, 5, 3}},
		{"generic", "atomic_uint v;", `
response=sample+_Generic(&v,atomic_uint*:2,unsigned int*:1)+_Generic(v,unsigned int:4,atomic_uint:8);
`, []byte{6, 7, 5}},
		{"compound", "", `response=atomic_exchange(&(atomic_int){sample},7);`, []byte{0, 1, 255}},
		{"staticptr", "int v; _Atomic(int *) addr=&v; atomic_int a; atomic_int *ptr=&a; struct S{atomic_int *p;}; struct S s={&a};", `
v=sample;
atomic_store(s.p,3);
int *p=atomic_load(&addr);
response=*p+atomic_load(ptr);
`, []byte{3, 4, 2}},
		{"signedzero", "_Atomic(float) f;", `
float expected=0.0f;
atomic_store(&f,-0.0f);
int r=atomic_compare_exchange_strong(&f,&expected,1.0f);
response=sample+2*r+atomic_compare_exchange_strong(&f,&expected,2.0f);
`, []byte{1, 2, 0}},
		{"flagmember", "struct Lock { unsigned char pad; atomic_flag f; }; struct Lock lock;", `
atomic_flag_clear(&lock.f);
unsigned r=atomic_flag_test_and_set(&lock.f);
response=sample+r+atomic_flag_test_and_set(&lock.f);
`, []byte{1, 2, 0}},
		{"floatwide", "_Atomic(double) v;", `
atomic_store(&v,1.25);
double old=atomic_exchange(&v,2.5);
response=sample+(old==1.25)+(atomic_load(&v)==2.5);
`, []byte{2, 3, 1}},
		{"computed", "atomic_int values[2];", `
unsigned i=0;
atomic_store(values+i++,sample);
int r=atomic_exchange(i?values:values+1,3);
response=i+r+atomic_load(values+0);
`, []byte{4, 5, 3}},
		{"flags", "struct Lock { unsigned char guard; atomic_flag held; }; struct Lock locks[2];", `
unsigned i=sample&1;
locks[i].guard=7;
atomic_flag_clear(&locks[i].held);
unsigned a=atomic_flag_test_and_set(&locks[i].held);
response=locks[i].guard+a+atomic_flag_test_and_set(&locks[i].held);
`, []byte{8, 8, 8}},
		{"arrayfield", "struct State {atomic_uint a[2];}; struct State s;", `
unsigned i=sample&1;
atomic_store(&s.a[i],sample);
unsigned old=atomic_fetch_add(&s.a[i],2); response=old+atomic_load(&s.a[i]);
`, []byte{2, 4, 0}},
		{"float", "_Atomic(float) f;", `
atomic_store(&f,1.5f);
float old=atomic_exchange(&f,2.5f);
response=sample+(old==1.5f)+(atomic_load(&f)==2.5f);
`, []byte{2, 3, 1}},
		{"nested", "int a[2]; int * _Atomic p; int * _Atomic *q=&p;", `
a[0]=sample;a[1]=2;
atomic_store(q,a);
int *r=atomic_exchange(q,a+1);
int *s=atomic_load(q);
response=*r+*s;
`, []byte{2, 3, 1}},
		{"doubleptr", "int value; int *p; _Atomic(int **) q;", `
value=sample;
p=&value;
atomic_store(&q,&p);
int **r=atomic_load(&q);
response=**r;
`, []byte{0, 1, 255}},
		{"atomicfield", "struct P { _Atomic(int *) p; }; struct P state; int v;", `
v=sample;
atomic_store(&state.p,&v);
int *a=atomic_load(&state.p);
response=*a;
`, []byte{0, 1, 255}},
		{"recordptr", "struct S {int x,y;}; _Atomic(struct S) items[2];", `
struct S a={sample,2};
unsigned i=sample&1;
atomic_store(items+i,a);
struct S r=atomic_load(&items[i]);
response=r.x+r.y;
`, []byte{2, 3, 1}},
		{"flagarray", "atomic_flag f[2];", `
unsigned int i=sample&1; atomic_flag_clear(&f[i]); atomic_flag_test_and_set(&f[i]);
response=sample+atomic_flag_test_and_set(&f[i]);
`, []byte{1, 2, 0}},
		{"byte", "atomic_uchar v;", `
atomic_store(&v,sample); response=atomic_load(&v);
`, []byte{0, 1, 255}},
		{"dynamic", "atomic_int v;", `
int order=0;atomic_store_explicit(&v,sample,order++);
int n=atomic_load_explicit(&v,order++); response=n+order;
`, []byte{2, 3, 1}},
		{"postpointer", "unsigned int a[3]; unsigned int * _Atomic p;", `
a[0]=sample;a[1]=1;p=a;unsigned int *q=p++;response=*q+*p++;
`, []byte{1, 2, 0}},
		{"wide", "atomic_llong v;", `
v=9223372036854775807LL;
long long old=atomic_fetch_add(&v,1);
response=(old>0)+2*(v<0)+sample;
`, []byte{3, 4, 2}},
		{"member", "struct S {atomic_uint a;}; struct S s;", `
s.a=sample;
unsigned int v=atomic_exchange(&s.a,3);
response=v+s.a;
`, []byte{3, 4, 2}},
		{"flagarg", "atomic_flag f; unsigned char set(atomic_flag *p){return atomic_flag_test_and_set(p);}", `
atomic_flag_clear(&f);
unsigned char a=set(&f);
response=a+set(&f)+sample;
`, []byte{1, 2, 0}},
		{"boolarg", "atomic_bool f; unsigned char set(atomic_bool *p){return atomic_exchange(p,1);}", `
f=0;
unsigned char a=set(&f);
response=a+set(&f)+sample;
`, []byte{1, 2, 0}},
		{"recordcopy", "struct S {int a;char b;}; _Atomic(struct S) s;", `
struct S r={sample,7};
s=r;
struct S y=s;
response=y.a+y.b;
`, []byte{7, 8, 6}},
		{"ptrcas", "int a[3]; int * _Atomic v;", `
v=a;
int *expected=a;
unsigned char ok=atomic_compare_exchange_strong(&v,&expected,a+1);
response=ok+(atomic_load(&v)==a+1)+sample;
`, []byte{2, 3, 1}},
		{"local", "", `
atomic_int n=sample;
atomic_int *p=&n;
(*p)++;
response=atomic_load(p);
`, []byte{1, 2, 0}},
		{"qualified", "volatile atomic_uint v; void f(volatile atomic_uint *p){*p+=1;}", `
v=sample;
f(&v);
response=v;
`, []byte{1, 2, 0}},
		{"direct", "_Atomic(int) v;", `
 v=sample+255;
 int x=v++;
 int y=++v;
 v+=2;
 response=(x==sample+255)+2*(y==sample+257)+4*(v==sample+259);
 `, []byte{7, 7, 7}},
		{"fetch", "atomic_uint v=ATOMIC_VAR_INIT(3);", `
 atomic_init(&v,0x100+sample);
 unsigned int prev=atomic_fetch_add_explicit(&v,1,memory_order_relaxed);
 unsigned int r=atomic_exchange(&v,8);
 atomic_fetch_or(&v,3);
 atomic_fetch_and(&v,9);
 atomic_fetch_xor(&v,2);
 atomic_fetch_sub(&v,1);
 atomic_thread_fence(memory_order_acquire);
 atomic_signal_fence(memory_order_release);
 response=(prev==sample+256)+2*(r==sample+257)+4*(atomic_load(&v)==10);
 `, []byte{7, 7, 7}},
		{"cas", "volatile atomic_int v;", `
 int e=1;
 atomic_store_explicit(&v,sample,memory_order_release);
 unsigned char ok=atomic_compare_exchange_weak_explicit(&v,&e,13,memory_order_acq_rel,memory_order_acquire);
 response=ok+e+atomic_load_explicit(&v,memory_order_consume);
 `, []byte{0, 15, 254}},
		{"flag", "atomic_flag f=ATOMIC_FLAG_INIT;", `
 atomic_flag_clear(&f);
 unsigned char a=atomic_flag_test_and_set_explicit(&f,memory_order_acquire);
 unsigned char b=atomic_flag_test_and_set(&f);
 atomic_flag_clear_explicit(&f,memory_order_release);
 response=sample+a+2*b+4*atomic_is_lock_free(&f);
 `, []byte{6, 7, 5}},
		{"bool", "atomic_bool flag;", `
 flag=sample;
 response=atomic_exchange(&flag,0)+2*flag;
 `, []byte{0, 1, 1}},
		{"array", "_Atomic unsigned int v[3];", `
 int i=0;
 atomic_store(&v[i++],sample);
 response=atomic_fetch_add(&v[0],2)+i+v[0];
 `, []byte{3, 5, 1}},
		{"parameter", `atomic_uint v;unsigned int add(atomic_uint *p){return atomic_fetch_add(p,2);}`, `
 v=sample;
 unsigned int before=add(&v); response=before+v;
 `, []byte{2, 4, 0}},
		{"record", `struct S {unsigned int a; unsigned char b;}; _Atomic(struct S) v;`, `
 struct S x={sample,5},y={9,7};
 atomic_store(&v,x);
 struct S old=atomic_exchange(&v,y);
 struct S e={1,7};
 unsigned char ok=atomic_compare_exchange_strong(&v,&e,x);
 struct S now=atomic_load(&v);
 response=old.a+e.a+now.b+ok;
 `, []byte{16, 17, 15}},
		{"pointer", `unsigned int a[4];_Atomic(unsigned int *) p;`, `
 a[1]=sample; a[2]=3;
 atomic_store(&p,a+1);
 unsigned int *q=atomic_fetch_add(&p,1);
 unsigned int *r=atomic_load(&p);
 response=*q+*r;
 `, []byte{3, 4, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := atomicSource(t, tc.decl+`
 volatile unsigned char command,sample,response;
 void main(void){for(;;){
 if(command==3)for(;;){}
 `+tc.body+`}}`)
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "byte" && strings.Contains(out.Listing, "JBC") {
				t.Fatal("byte load/store masked interrupts")
			}
			if tc.name == "flag" && (!strings.Contains(out.Listing, "XCH A") || strings.Contains(out.Listing, "JBC")) {
				t.Fatal(out.Listing)
			}
			runStorage(t, src, out, []byte{0, 1, 255}, tc.want)
		})
	}
}

func TestAtomicDiagnostics(t *testing.T) {
	for _, tc := range []struct{ decl, body, want string }{
		{"struct Lock { atomic_flag held; }; [[djnz51::xdata]] struct Lock lock;", "", "conflicting"},
		{"typedef int (*Fn)(int); _Atomic(Fn) f; int g(void){return 1;}", "atomic_store(&f,g);", "invalid arguments"},
		{"typedef int (*Fn)(int); _Atomic(Fn) f; int (*e)(void);", "atomic_compare_exchange_strong(&f,&e,0);", "invalid arguments"},
		{"typedef int (*Fn)(int); _Atomic(Fn) f;", "atomic_fetch_add(&f,1);", "invalid arguments"},
		{"typedef int (*Fn)(int); _Atomic(Fn) f;", "Fn *p=&f;", "incompatible"},
		{"_Atomic(int) a; int *p;", "atomic_store(&a,p);", "scalar"},
		{"_Atomic(float) v;", "atomic_fetch_add(&v,1);", "invalid arguments"},
		{"int * _Atomic p;", "int **q=&p;", "incompatible"},
		{"_Atomic(const int) v;", "", "unqualified"},
		{"_Atomic(atomic_int) v;", "", "unqualified"},
		{"int v;", "atomic_load(&v);", "pointer to atomic"},
		{"atomic_uint v;", "atomic_load_explicit(&v,memory_order_release);", "invalid memory order"},
		{"atomic_uint v;", "atomic_store_explicit(&v,2,memory_order_acquire);", "invalid memory order"},
		{"atomic_uint v;", "unsigned int e=0;atomic_compare_exchange_weak_explicit(&v,&e,2,memory_order_release,memory_order_acquire);", "failure order"},
		{"atomic_uint v;", "atomic_flag_clear(&v);", "flag operation"},
		{"atomic_int v;", "int *p=&v;", "atomic pointer"},
		{"unsigned char v;void f(atomic_flag *p){atomic_flag_clear(p);}", "f(&v);", "atomic pointer"},
		{"struct S {int x;}; _Atomic(struct S) v;", "v.x=1;", "atomic aggregate"},
		{"struct S {int x;}; struct Box {_Atomic(struct S) v;}; struct Box b;", "b.v.x=1;", "atomic aggregate"},
		{"const atomic_uint v=1;", "atomic_store(&v,0);", "const atomic"},
	} {
		src := atomicSource(t, tc.decl+" void main(void){"+tc.body+"}")
		if _, err := Compile([]byte(src), false); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %s: want %q, got %v", tc.decl, tc.body, tc.want, err)
		}
	}
}
