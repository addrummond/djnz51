package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// These are translation probes. Runtime evidence comes from the simulator
// suites. Keep each case independent so a diagnostic cannot hide later gaps.
func TestC11Compatibility(t *testing.T) {
	const (
		ok        = iota // valid C11, emits a HEX image
		excluded         // valid C11, deliberately outside the target dialect
		invalid          // requires a diagnostic
		extension        // rejected by strict C11, accepted by djnz51
	)
	cases := []struct {
		name       string
		kind       int
		diagnostic string
		file, body string
	}{
		{"6.2-inner-linkage", ok, "", "static int v; int read(void){extern int v;return v;}", "v=42;out=read();"},
		{"6.2-composite-array", ok, "", "extern int a[]; int a[3]; extern int a[];", "_Static_assert(sizeof a==3*sizeof(int),\"a\");"},
		{"6.2-tag-name", ok, "", "struct x { int x; }; typedef struct x x;", "x a={42};goto x; x:out=a.x;"},
		{"6.2-redeclare-typedef", invalid, "", "typedef int T; typedef long T;", ""},
		{"6.3-short-promotion", ok, "", "", "short x=1;unsigned short y=2;_Static_assert(_Generic(+x,int:1,default:0) && _Generic(+y,unsigned:1,default:0),\"promotion\");"},
		{"6.3-qualified-conditional", ok, "", "", "int i;const int *x=&i;volatile int *y=&i;_Static_assert(_Generic(out?x:y,const volatile int*:1,default:0),\"cv\");"},
		{"6.3-function-decay", ok, "", "int f(void){return 42;}", "out=(***f)();"},
		{"6.3-void-pointer", ok, "", "", "int a=42; void *p=&a; int *q=p; out=*q;"},
		{"6.4-hex-real", ok, "", "", "out=(int)(0x1.5p+5f);"},
		{"6.4-concatenation", ok, "", "", "char a[]=\"\\x41\" \"B\";out=a[1];"},
		{"6.4-keyword", invalid, "", "int return;", ""},
		{"6.5-symmetric-index", ok, "", "", "int a[2]={1,42};out=1[a];"},
		{"6.5-compound-array", ok, "", "", "out=((int[]){41,42})[1];"},
		{"6.5-conditional-record", ok, "", "struct S {int x;};", "struct S a={42},b={1};out=(out?b:a).x;"},
		{"6.5-nonmodifiable-record", invalid, "", "struct S{const int i;};", "struct S a={1},b={2};a=b;"},
		{"6.5-pointer-sum", invalid, "", "", "int a[2];out=(a+a)!=0;"},
		{"6.6-short-circuit", ok, "", "", "_Static_assert(1 || (1/0),\"or\");_Static_assert((1?42:1/0)==42,\"conditional\");"},
		{"6.6-address-offset", ok, "", "int a[3];int *p=&a[2]-1;", "out=p==a+1;"},
		{"6.6-nonconstant", invalid, "", "int a; int b=a;", ""},
		{"6.7-atomic-callback", ok, "", "typedef int (*Fn)(int); _Atomic(Fn) f;int inc(int x){return x+1;}", "f=inc;out=f(41);"},
		{"6.7-aligned-callback", ok, "", "struct S{_Alignas(0) int (*fn)(int);};int inc(int x){return x+1;}", "struct S s={inc};out=s.fn(41);"},
		{"6.7-flexible-pointers", ok, "", "struct S{int n;int *a[];};int get(struct S*s){return *s->a[1];}", "_Static_assert(sizeof(struct S)==sizeof(int),\"prefix\");"},
		{"6.7-flexible-records", ok, "", "struct T{int x;};struct S{int n;struct T a[];};int get(struct S*s){return s->a[1].x;}", "_Static_assert(sizeof(struct S)==sizeof(int),\"prefix\");"},
		{"6.7-flexible-size", invalid, "incomplete", "struct S { int n; int *a[]; } s;", "out=sizeof s.a;"},
		{"6.7-atomic-array", invalid, "", "typedef int A[3];_Atomic(A) x;", ""},
		{"6.7-array-parameter", ok, "", "int f(int a[static restrict 2]){return a[1];}", "int a[2]={1,42};out=f(a);"},
		{"6.7-initializer-order", ok, "", "", "int a[4]={[2]=1,[0]=1,42};out=a[1];"},
		{"6.7-ellipsis", invalid, "", "int f(int,...,int);", ""},
		{"6.7-void-list", invalid, "", "int f(void,int);", ""},
		{"6.7-inline-typedef", invalid, "inline requires a function declaration", "inline typedef int T;", ""},
		{"6.7-inline-function-typedef", invalid, "inline requires a function declaration", "typedef inline int F(void);", ""},
		{"6.7-inline-tag", invalid, "inline requires a function declaration", "inline struct S {int a;};", ""},
		{"6.7-inline-block-tag", invalid, "inline requires a function declaration", "", "inline enum E {A};"},
		{"6.7-inline-via-typedef", ok, "", "typedef int F(void); inline F f; inline int f(void){return 42;}", "out=f();"},
		{"6.7-inline-object", extension, "", "inline int x=42;", "out=x;"},
		{"6.8-duff", ok, "", "", "int n=2;switch(out){case 0: do {out++;case 1: out++;}while(--n);}"},
		{"6.8-switch-promotion", invalid, "", "", "unsigned x=0;switch(x){case -1:break;case 65535u:break;}"},
		{"6.8-vla-label", invalid, "", "", "goto L;int a[out];L:out=1;"},
		{"6.9-identifier-list", ok, "", "int f(int,double);int f(a,b) float b;unsigned char a;{return a+(int)b;}", "out=f(40,2.0);"},
		{"6.9-volatile-record", ok, "", "struct S{int x;};int get(volatile struct S s){return s.x;}", "struct S s={42};out=get(s);"},
		{"6.9-tentative-record", ok, "", "struct S s;struct S *p=&s;struct S{int x;};", "s.x=42;out=p->x;"},
		{"6.9-premature-size", invalid, "incomplete", "struct S s;int f(void){return sizeof s;}struct S{int x;};", ""},
		{"6.9-group", ok, "", "int f(a,b)struct S{int x;} *a,*b;{return a->x+b->x;}", ""},
		{"6.9-old-address", ok, "", "int f(); int v=42; int g(void){return f(&v);} int f(p) int *p;{return *p;}", "out=g();"},
		{"6.9-inherited-static", ok, "", "static int a[3];static int a[];", "_Static_assert(sizeof a==3*sizeof(int),\"length\");"},
		{"6.9-inherited-initializer", ok, "", "extern int a[3];int a[]={1};", "_Static_assert(sizeof a==3*sizeof(int),\"length\");out=a[2];"},
		{"6.9-excess-initializer", invalid, "", "extern int a[1];int a[]={1,2};", ""},
		{"6.9-incomplete-tentative", ok, "", "int a[];", "a[0]=42;out=a[0];"},
		{"6.9-prototype-mismatch", invalid, "", "int f(float);int f(x) float x;{return x;}", ""},
		{"6.10-rescan", ok, "", "#define A(x) B(x)\n#define B(x) ((x)+1)\n#define JOIN(a,b) a##b\n", "out=JOIN(A,)(41);"},
		{"6.10-short-circuit", ok, "", "#if 0 && (1/0)\n#error unexpected\n#endif", ""},
		{"6.10-missing-endif", invalid, "", "#if 1", ""},
		{"qualified-pointer-member", ok, "", "struct S {int *p;};int i;const struct S s={&i};", "_Static_assert(_Generic(&s.p,int *const *:1,default:0),\"slot\"); *s.p=1;"},
		{"qualified-matrix", ok, "", "struct S{unsigned char a[2][3];}; const struct S s={0};", "_Static_assert(_Generic(s.a,const unsigned char (*)[3]:1,default:0),\"matrix\");"},
		{"combined-qualifiers", ok, "", "struct S{const unsigned char a[2];}; volatile struct S s;", "_Static_assert(_Generic(s.a,const volatile unsigned char*:1,default:0),\"both\");"},
		{"qualified-member-write", invalid, "", "struct S{int a[2];};const struct S s={{1,2}};", "s.a[1]=0;"},
		{"brace-mismatch", invalid, "", "", "int a[1]={{1,2}};"},
		{"volatile-member-address", invalid, "", "struct S {int a;};void f(volatile struct S *p){int *q=&p->a;out=*q;}", ""},
		{"qualified-member-param", ok, "", "struct S{unsigned char a[2];}; void f(const struct S s){_Static_assert(_Generic(s.a,const unsigned char*:1,default:0),\"member\");}", ""},
		{"const-typedef-slots", ok, "", "typedef int *Slots[2]; int a,b; const Slots v={&a,&b};", "_Static_assert(_Generic(v,int *const *:1,default:0),\"const slots\");*v[1]=1;"},
		{"const-typedef-write", invalid, "", "typedef int *Slots[2]; int a,b; const Slots v={&a,&b};", "v[1]=&a;"},
		{"volatile-typedef-slots", ok, "", "typedef int *Slots[2]; int a,b; volatile Slots v={&a,&b};", "_Static_assert(_Generic(v,int *volatile *:1,default:0),\"volatile slots\");*v[1]=1;"},
		{"slot-row-prototype", ok, "", "int f(int *[][2]);int f(int *(*p)[2]){return *p[0][1];}", "int a=42; int *m[1][2]={{&a,&a}};out=f(m);"},
		{"slot-row-target", invalid, "", "int f(int *[][2]);int f(unsigned *(*p)[2]){return *p[0][1];}", ""},
		{"slot-row-bound", invalid, "", "int f(int *[][2]);int f(int *(*p)[3]){return *p[0][1];}", ""},
		{"slot-row-const", invalid, "", "int f(int *p[][2]){return *p[0][1];}", "const int a=42; const int *m[1][2]={{&a,&a}};out=f(m);"},
		{"slot-row-const-param", invalid, "", "int f(int *(*const p)[2]){p++;return *p[0][1];}", ""},
		{"slot-row-volatile", ok, "", "int f(volatile int *p[][2]){return *p[0][1];}", "volatile int a=42; volatile int *m[1][2]={{&a,&a}};out=f(m);"},
		{"anonymous-row-prototype", ok, "", "int f(int (*)[2]);int f(int (*p)[2]){return (*p)[1];}", "int a[2]={2,42};out=f(&a);"},
		{"different-row-prototype", invalid, "", "int f(int (*)[2]);int f(int (*p)[3]){return (*p)[1];}", ""},
		{"qualified-member", ok, "", "struct S{unsigned char a[2];}; const struct S s={{1,2}};", "_Static_assert(_Generic(s.a,const unsigned char*:1,default:0),\"member\");"},
		{"qualified-row", ok, "", "typedef const unsigned char CB; CB a[2][3]={{1}}; int read(CB (*p)[3]){return p[0][1];}", "out=read(a);"},
		{"scope-extern", ok, "", "void f(void){extern int Token;} typedef int Token;", "Token x=2;out=x;"},
		{"star-prototype", ok, "", "void f(int n,int a[*]);void f(int n,int a[n]){out=a[n-1];}", "int a[2]={1,3};f(2,a);"},
		{"star-object", invalid, "", "", "int a[*];"},
		{"generic-row", ok, "", "int a[3];", "_Static_assert(_Generic(&a,int (*)[3]:1,default:0),\"row\");"},
		{"generic-slot", ok, "", "", "int *slots[2];_Static_assert(_Generic(slots[0],int *:1,default:0),\"slot\");"},
		{"forward", ok, "", "struct A;struct B{struct A *a;};struct A{struct B *b;};", "struct A a={0};out=sizeof a;"},
		{"opaque", ok, "", "typedef struct Node Node;void f(Node *);struct Node{int x;};void f(Node *p){out=p->x;}", "Node n={1};f(&n);"},
		{"function-type", ok, "", "typedef int F(int);F inc;int inc(int n){return n+1;}", "F *p=inc;out=p(2);"},
		{"pointer-slots", ok, "", "int x,*p=&x,**slots[2]={&p,&p};", "int **q=slots[1];out=**q;"},
		{"pointer-result", ok, "", "int x,*p=&x;int **get(void){return &p;}", "**get()=12;out=x;"},
		{"row-field", ok, "", "struct S{int (*row)[3];};int a[2][3];", "struct S s={a};int (*p)[3]=s.row;out=p[0][2];"},
		{"anonymous-struct", ok, "", "struct S{struct{int x,y;};};", "struct S s={1,2};out=s.y;"},
		{"end-pointer", ok, "", "int a[3];int *end=a+3;int *also=&a[3];", "out=end==also;"},
		{"computed-null", ok, "", "int *zero=(1-1);", "int *p=2-2;out=p==zero;"},
		{"vla-alias", ok, "", "", "unsigned n=(out&3)+1;typedef int A[n];A a;out=sizeof a;"},
		{"align-row", ok, "", "", "out=_Alignof(int (*)[3]);"},
		{"ptr-update", ok, "", "", "int a[2]={1,2};int *p=a+1;out=*--p;"},
		{"ucn", ok, "", "#define \\u03B1 4\nint \\U000003B2;", "β=α;out=\\u03B2;"},
		{"matrix-result", ok, "", "int m[2][3];int (*get(void))[3]{return m;}", "out=get()[1][2];"},
		{"callback-result", ok, "", "typedef int (*Op)(int);typedef Op (*Factory)(void);int f(int x){return x;} Op get(void){return f;}", "Factory factory=get;out=factory()(7);"},
		{"aggregate-comma", ok, "", "struct V{int x;};", "struct V v={7};out=(out++,v).x;"},
		{"aggregate-subobject", ok, "", "struct A{int x;};struct B{struct A a;};struct B get(void){struct B b={{4}};return b;}", "struct A a=get().a;out=a.x;"},
		{"literal-pointer", ok, "", "char *text=\"a\";", "out=text[0];"},
		{"short-identity", invalid, "incompatible pointer", "", "short n;int *p=&n;"},
		{"char-identity", invalid, "incompatible pointer", "", "char n;unsigned char *p=&n;"},
		{"short-prototype", invalid, "conflicting", "void f(short);void f(int x){}", ""},
		{"char-prototype", invalid, "conflicting", "void f(char);void f(unsigned char x){}", ""},
		{"register-address", invalid, "register object", "", "register int x=1;int *p=&x;"},
		{"register-parameter", invalid, "register object", "void f(register int x){int *p=&x;}", ""},
		{"short-argument", invalid, "incompatible pointer", "void f(int *p){*p=1;}", "short x;f(&x);"},
		{"different-member", invalid, "incompatible pointer", "struct S{short x;};", "struct S v;int *p=&v.x;"},
		{"bad-reassignment", invalid, "incompatible pointer", "short s;void f(int *p){p=&s;}", ""},
		{"incomplete-record", invalid, "incomplete", "struct A;", "struct A a;"},
		{"widths", ok, "", "", `_Static_assert(sizeof(int)==2 && sizeof(long)==4 && sizeof(long long)==8 && sizeof(void*)==2 && (char)-1>0,"model");`},
		{"literal", ok, "", "", `_Static_assert(0xffff == 65535U && 65536L > 0 && (1ULL<<63)>0,"constants");`},
		{"promotion", ok, "", "", `_Static_assert((unsigned char)255 + 1 == 256 && -1 < 1L && -1 > 1u,"promotion");`},
		{"char-escape", ok, "", "", `out='\101'+'\x41';`},
		{"adjacent-strings", ok, "", "", `out=sizeof("a" "b");`},
		{"line", ok, "", "#line 70\n_Static_assert(__LINE__==70,\"line\");", ""},
		{"macros", ok, "", "#define JOIN(x,y) x##y\n#define PICK(x,...) JOIN(x,__VA_ARGS__)", "PICK(o,ut)=7;"},
		{"predefined", ok, "", "#if !defined(__STDC__) || __STDC_VERSION__ < 201112L\n#error C11\n#endif", ""},
		{"func", ok, "", "", "out=sizeof __func__;"},
		{"directive-trigraph", excluded, "unsupported declaration", "??=define VALUE 1", "out=VALUE;"},
		{"digraph", excluded, `expected ";"`, "", "int x<:2:>={1,2}; out=x<:0:>;"},
		{"brace-digraph", excluded, "expected", "", "<% out=1; %>"},
		{"directive-digraph", excluded, "unsupported declaration", "%:define VALUE 1", "out=VALUE;"},
		{"paste-digraph", excluded, "expected identifier or expression", "#define JOIN(a,b) a %:%: b", "JOIN(o,ut)=1;"},
		{"logical-value", ok, "", "", "out=(out && 1) || 0;"},
		{"comma", ok, "", "", "out=(out=1,2);"},
		{"assignment-value", ok, "", "", "int x; out=(x=3);"},
		{"short-circuit", ok, "", "", "if(out && out<2) out++;"},
		{"unevaluated", ok, "", "", "out=sizeof(out++);"},
		{"conditional", ok, "", "", "out=out?5:3;"},
		{"control", ok, "", "", "for(int i=0;i<4;i++){switch(i){case 1:continue;case 2:goto done;default:break;}} done: out=1;"},
		{"static-local", ok, "", "", "static int n; out=++n;"},
		{"block-extern", ok, "", "", "extern volatile int out; out++;"},
		{"tentative", ok, "", "int n; int n;", "out=n;"},
		{"typedef-repeat", ok, "", "typedef unsigned U; typedef unsigned U;", "out=sizeof(U);"},
		{"incomplete-array", ok, "", "extern int a[]; int a[2];", "out=a[1];"},
		{"inline", ok, "", "static inline int inc(int n){return n+1;}", "out=inc(4);"},
		{"nonprototype", ok, "", "int f(); int f(int x){return x;}", "out=f(7);"},
		{"enum", ok, "", "enum E{A=1,B=A+2};", "enum E e=B; out=e;"},
		{"layout", ok, "", "struct S{char a; int b;};", `_Alignas(1) char c; out=_Alignof(struct S)+sizeof c;`},
		{"bitfield", ok, "", "struct B{unsigned x:3; unsigned y:5;};", "struct B b={1,2}; b.x++; out=b.y;"},
		{"anonymous-union", ok, "", "struct S{union{int x; unsigned y;};};", "struct S v={.x=5};out=v.x;"},
		{"flexible", ok, "", "struct S{int n; char buf[];};", "out=sizeof(struct S);"},
		{"recursive-tag", ok, "", "struct N{struct N *next;};", "out=sizeof(struct N);"},
		{"aggregate", ok, "", "struct S{int x;}; struct S id(struct S s){return s;}", "struct S a={3}; struct S b; b=id(a);out=b.x;"},
		{"compound", ok, "", "struct S{int x;};", "struct S s=(struct S){.x=2};out=s.x;"},
		{"designator", ok, "", "", "int a[3]={[2]=4};out=a[2];"},
		{"override", ok, "", "", "int a[2]={1,[0]=2}; out=a[0];"},
		{"matrix", ok, "", "", "int a[2][2]={{1,2},{3,4}};out=a[1][1];"},
		{"pointer-array", ok, "", "", "int n=1; int *a[1]={&n};out=*a[0];"},
		{"pointer-step", ok, "", "", "int a[2]={1,2}; int *p=a; ++p; out=*p;"},
		{"pointer-difference", ok, "", "", "int a[2]; int *p=a; out=(p+1)-p;"},
		{"pointer-pointer", ok, "", "", "int n=1; int *p=&n; int **q=&p; out=**q;"},
		{"void-pointer", ok, "", "", "int n=1; void *p=&n; int *q=p; out=*q;"},
		{"restrict", ok, "", "int get(int *restrict p){return *p;}", "int v=3; out=get(&v);"},
		{"array-param", ok, "", "int first(int a[static 1]){return a[0];}", "int a[1]={1};out=first(a);"},
		{"callback", ok, "", "int f(int n){return n;}", "int (*p)(int)=f;out=p(1);"},
		{"variadic", ok, "", "#include <stdarg.h>\nint f(int n,...){va_list ap;va_start(ap,n); int x=va_arg(ap,int);va_end(ap);return x;}", "out=f(1,(char)3);"},
		{"stdint", ok, "", "#include <stdint.h>", "uint_least16_t n=UINT16_C(17);out=n;"},
		{"stddef", ok, "", "#include <stddef.h>", "out=sizeof(max_align_t);"},
		{"string-size", ok, "", "", `out=sizeof("ab");`},
		{"concat", ok, "", `const char s[]="a" "b";`, "out=s[1];"},
		{"and", ok, "", "", "out=out && 1;"},
		{"or", ok, "", "", "out=out || 1;"},
		{"bool-conversion", ok, "", "", "_Bool b=out; out=b;"},
		{"pointer-post", ok, "", "", "int a[2]={3,4};int *p=a;out=*p++;"},
		{"pointer-index", ok, "", "", "int a[2]={3,4};int *p=a;out=p[1];"},
		{"pointer-equality", ok, "", "", "int a[2];int *p=a;out=p==a;"},
		{"struct-pointer", ok, "", "struct S{int a;};", "struct S s={3}; struct S *p=&s;out=p->a;"},
		{"string-array", ok, "", `static const char s[]="ab";`, "out=s[1];"},
		{"nest", ok, "", "struct A{int a;}; struct B{struct A a;};", "struct B b={{1}};out=b.a.a;"},
		{"union", ok, "", "union U{unsigned a; int b;};", "union U v={.b=7};out=v.b;"},
		{"long-long", ok, "", "#include <stdint.h>", "uint64_t x=UINT64_C(31415926535);out=(int)(x>>32);"},
		{"iso646", ok, "", "#include <iso646.h>", "if(out and 1)out=0;"},
		{"stdbool", ok, "", "#include <stdbool.h>", "bool b=true; out=b;"},
		{"offsetof", ok, "", "#include <stddef.h>\nstruct S{int x;int y;};", "out=offsetof(struct S,y);"},
		{"stdalign", ok, "", "#include <stdalign.h>", "alignas(1) char v; out=alignof(char);"},
		{"noreturn", ok, "", "#include <stdnoreturn.h>\nnoreturn void stop(void){for(;;){}}", "stop();"},
		{"limits", ok, "", "#include <limits.h>", `_Static_assert(CHAR_BIT==8 && UINT_MAX==65535 && LLONG_MAX>LONG_MAX,"limits");`},
		{"void-size", invalid, "sizeof void is unsupported", "", "out=sizeof(void);"},
		{"non-lvalue", invalid, "expected a modifiable lvalue", "", "1=2;"},
		{"nonconstant-case", invalid, "expected integer constant expression", "", "switch(out){case out:break;}"},
		{"bad-typedef", invalid, "conflicting declaration of \"T\"", "typedef int T; typedef long T;", ""},
		{"bad-restrict", invalid, "expected identifier", "", "int restrict x;"},
		{"illegal-specifier", invalid, "conflicting integer sign specifiers", "", "unsigned signed int x;"},
		{"bad-literal", invalid, "unsupported integer literal \"08\"", "", "out=08;"},
		{"unresolved-label", invalid, "undefined label \"missing\"", "", "goto missing;"},
		{"bad-shift-ice", invalid, "invalid shift count in constant expression", "", `_Static_assert(1u<<16,"range");`},
		{"assert", invalid, "static assertion failed: bad", "", `_Static_assert(0,"bad");`},
		{"duplicate-case", invalid, "duplicate case value", "", "switch(out){case 1:break; case 1:break;}"},
		{"duplicate-default", invalid, "duplicate default", "", "switch(out){default:break; default:break;}"},
		{"const-write", invalid, "assignment to const local \"x\"", "", "const int x=3; x=4;"},
		{"discard-const", invalid, "pointer assignment discards const", "", "const int x=3; int *p=&x; out=*p;"},
		{"incompatible-pointer", invalid, "incompatible pointer initializer", "", "int n=0; long *p=&n; out=p!=0;"},
		{"void-object", invalid, "void local \"x\"", "", "void x;"},
		{"bad-return", invalid, "expected a return value", "int f(void){return;}", "out=f();"},
		{"void-return", invalid, "value returned from void function", "", "return 1;"},
		{"break", invalid, "break outside loop or switch", "", "break;"},
		{"undeclared", invalid, "\"missing\" is not a declared function", "", "out=missing();"},
		{"wrong-count", invalid, "expected 0 arguments for f", "int f(void){return 2;}", "out=f(1);"},
		{"bound", invalid, "expected array size in 1..65535", "", "int a[0];"},
		{"duplicate-member", invalid, "duplicate field \"x\"", "struct S {int x; int x;};", ""},
		{"bitfield-size-generic", invalid, "", "struct S{unsigned x:3;} s;", "out=sizeof _Generic(0,int:s.x);"},
		{"bitfield-size-address", invalid, "", "struct S{unsigned x:3;} s;", "out=sizeof &s.x;"},
		{"bitfield-generic-address", invalid, "", "struct S{unsigned x:3;} s;", "out=_Generic(&s.x,default:0);"},
		{"bitfield-size-promoted", ok, "", "struct S{unsigned x:3;} s;", "out=sizeof +_Generic(0,int:s.x);"},
		{"bitfield-promote", ok, "", "struct S{unsigned x:15;unsigned y:16;} s;", "_Static_assert(_Generic(+s.x,int:1,default:0),\"narrow\");_Static_assert(_Generic(+s.y,unsigned:1,default:0),\"wide\");"},
		{"bitfield-address", invalid, "", "struct S{unsigned x:3;} s;", "out=(&s.x!=0);"},
		{"bitfield-indirect-size", invalid, "", "struct S{unsigned x:3;} s;", "out=sizeof (&s)->x;"},
		{"size-address-temp", invalid, "", "", "out=sizeof &(1+2);"},
		{"size-index-scalar", invalid, "", "", "out=sizeof out[0];"},
		{"size-indirect-register", invalid, "", "", "register int r;out=sizeof &r;"},
		{"generic-bitfield-unselected", invalid, "", "struct S{unsigned x:3;} s;", "out=_Generic(0,int:1,default:sizeof &s.x);"},
		{"generic-size-lvalue", ok, "", "struct S{unsigned x:3;int y;} s;", "out=sizeof &_Generic(0,int:s.y,default:s.x);"},
		{"generic-size-indirect", ok, "", "struct S{unsigned x:3;int y;} s[1];", "out=sizeof &s->y;"},
		{"generic-size-register-pointer", ok, "", "", "int n;register int *r=&n;out=sizeof &*r;"},
		{"generic-size-enumerator", invalid, "", "enum{A=2};", "out=sizeof &A;"},
		{"generic-address-function", ok, "", "int f(void){return 1;}", "out=sizeof &f;"},
		{"generic-address-compound", ok, "", "", "out=sizeof &(int){3};"},
		{"generic-address-comma", invalid, "", "int n;", "out=sizeof &(0,n);"},
		{"generic-size-record-result", invalid, "", "struct S{int a;}; struct S f(void){struct S s={3};return s;}", "out=sizeof &f().a;"},
		{"negative-bitfield", invalid, "invalid bit-field type or width", "struct S {unsigned x:-1;};", ""},
		{"align", invalid, "extended alignment requires", "", "_Alignas(3) int x;"},
		{"conflicting", invalid, "conflicting or duplicate declaration of \"f\"", "int f(int); long f(int);", ""},
		{"duplicate-local", invalid, "duplicate local declaration \"a\"", "", "int a; int a;"},
		{"duplicate-param", invalid, "duplicate parameter \"x\"", "int f(int x,int x){return x;}", "out=f(1,2);"},
		{"redefine-param", invalid, "duplicate local declaration \"x\"", "int f(int x){int x=3;return x;}", "out=f(1);"},
		{"bad-storage", invalid, "unsupported declaration starting with \"extern\"", "static extern int n;", ""},
		{"enum-redefinition", invalid, "conflicting declaration of \"A\"", "enum E{A,A};", ""},
		{"bad-operands", invalid, "expected pointer comparison or difference", "", "int x; int *p=&x; out=p+p!=0;"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "probe.c")
			src := "volatile int out;\n" + tc.file + "\nvoid main(void){" + tc.body + "}\n"
			if err := os.WriteFile(path, []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			if os.Getenv("DJNZ51_TEST_CLANG") == "1" {
				// Match integer widths and plain char. C11 still permits f().
				cmd := exec.Command("clang", "-target", "msp430", "-ffreestanding", "-funsigned-char",
					"-std=c11", "-pedantic-errors", "-Wno-strict-prototypes", "-fsyntax-only", path)
				b, err := cmd.CombinedOutput()
				if (err != nil) != (tc.kind == invalid || tc.kind == extension) || (err != nil && !strings.Contains(string(b), "probe.c:")) {
					t.Errorf("clang: %v %s", err, b)
				}
			}
			err := runDevice([]string{"-o", filepath.Join(dir, "probe.hex"), path})
			if tc.kind == ok || tc.kind == extension {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected a diagnostic")
			}
			msg := strings.ReplaceAll(err.Error(), dir+"/", "")
			if !strings.Contains(msg, "probe.c:") || !strings.Contains(msg, tc.diagnostic) {
				t.Fatalf("want diagnostic containing %q, got %s", tc.diagnostic, msg)
			}
			t.Log(msg)
		})
	}
}
