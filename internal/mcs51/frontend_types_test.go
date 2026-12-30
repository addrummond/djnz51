package mcs51

import (
	"bytes"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/target"
)

const operators = `typedef int (*Op)(int);
int inc(int n){return n+1;} int dec(int n){return n-1;}
`

func checkFrontendProgram(t *testing.T, body string, want []byte) {
	src := "volatile unsigned char command,sample,response;\n" + body + `
int main(void){for(;;){if(command==3)for(;;){}response=apply(sample,41);}}`
	path := filepath.Join(t.TempDir(), "probe.c")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("DJNZ51_TEST_CLANG") == "1" {
		exe := filepath.Join(t.TempDir(), "clang")
		c := exec.Command("clang", "-std=c11", "-pedantic-errors", "-O2", "-x", "c", "-", "-o", exe)
		c.Stdin = strings.NewReader("#include <stdio.h>\n" + strings.ReplaceAll(body, "[[djnz51::xdata]]", "") +
			`int main(void){putchar(apply(0,41));putchar(apply(1,41));}`)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if got, err := exec.Command(exe).Output(); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("native %v, got %v want %v", err, got, want)
		}
	}
	units, err := preprocess([]string{path}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, device := range []string{"efm8lb12f32e", "efm8lb12f64e"} {
		t.Run(device, func(t *testing.T) {
			dev, err := target.Parse(device)
			if err != nil {
				t.Fatal(err)
			}
			out, err := (buildCache{}).measure(units, Options{Target: dev})
			if err != nil {
				t.Fatal(err)
			}
			runStorage(t, string(units[0].Source), out, []byte{0, 1}, want)
		})
	}
}
func TestFrontendPaths(t *testing.T) {
	for _, form := range []string{"m[i][1]", "(*(m+i))[1]", "(*(*(m+i)+1))", "1[m[i]]", "(**&m[i][1])", "(*m)[1]", "m[0][1]", "(*get(i))[1]", "(*(1+*(i+m)))", "(*(&m[i]))[1]", "(i?dec:inc)", "*(&m[i][1])"} {
		t.Run(form, func(t *testing.T) {
			want := []byte{42, 40}
			if form == "(*m)[1]" || form == "m[0][1]" {
				want[1] = 42
			}
			checkFrontendProgram(t, operators+`Op m[2][2]={{dec,inc},{inc,dec}};
 Op (*get(unsigned i))[2]{return m+i;}
 int apply(unsigned i,int n){return (`+form+`)(n);}`, want)
		})
	}
}
func TestFrontendAggregates(t *testing.T) {
	for name, body := range map[string]string{
		"nested": `struct S{unsigned char a;union{struct{unsigned char b;union{int c;unsigned char d[3];};};long e;};union{int f;unsigned char g;};unsigned char h;};
 int apply(unsigned i,int n){struct S s[2]={{1,{{2,{3}}},{4},5},{.a=1,.b=2,.c=3,.f=4,.h=5}};struct S r=s[i];return r.a+r.b+r.c+r.f+r.h+27;}`,
		"member": operators + `struct S{union{struct{int pad;Op m[2][2];};long other;};int last;};
 int apply(unsigned i,int n){struct S s[2]={[1]={.pad=1,.m={{inc,dec},{dec,inc}},.last=2}};return (*((s+1)->m+i))[i](n)+s[1].pad+s[1].last-3;}`,
		"rows": `int a[2][2]={{42,40},{40,42}}; typedef int Row[2]; Row *p[2]={a,a+1};
 int apply(unsigned i,int n){Row *(*q)[2]=&p;return (*(*q)[i])[i];}`,
	} {
		t.Run(name, func(t *testing.T) { checkFrontendProgram(t, body, []byte{42, 42}) })
	}
}

func TestFrontendCombinations(t *testing.T) {
	const data = `{{dec,inc},{inc,dec}}`
	for _, decl := range []string{
		"int (*m[2][2])(int)=" + data + ";",
		"typedef Op Row[2]; Row m[2]=" + data + ";",
		"typedef Op Table[][2]; Table m=" + data + ";",
		"typedef int Fn(int); typedef Fn *Row[2]; Row m[2]=" + data + ";",
		"Op const m[2][2]=" + data + ";",
	} {
		for _, expr := range []string{"1[*(i+m)]", "(*(*(m+i)+1))", "(*(&m[i]))[1]"} {
			t.Run(decl+expr, func(t *testing.T) {
				checkFrontendProgram(t, operators+decl+"int apply(unsigned i,int n){return ("+expr+")(n);}", []byte{42, 40})
			})
		}
	}
	for name, body := range map[string]string{
		"common":             `union U{struct{Op a;} x;struct{Op b;} y;};union U u[2]={{{inc}},{{dec}}};int apply(unsigned i,int n){return u[i].y.b(n);}`,
		"literal":            `int apply(unsigned i,int n){return ((Op[]){inc,dec})[i](n);}`,
		"matrixLiteral":      `int apply(unsigned i,int n){return ((Op[][2]){{dec,inc},{inc,dec}})[i][1](n);}`,
		"nullable":           `int apply(unsigned i,int n){Op f=i?0:inc;return f?f(n):n-1;}`,
		"reversedNull":       `int apply(unsigned i,int n){Op f=i?dec:0;return 0==f?n+1:f(n);}`,
		"conditionalFactory": `Op first(void){return inc;} Op second(void){return dec;} int apply(unsigned i,int n){return (i?second:first)()(n);}`,
		"indirectSlot":       `Op x=dec;Op *slot(void){return &x;}Op *(*get)(void)=slot;int apply(unsigned i,int n){*get()=i?dec:inc;return x(n);}`,
		"effects": `Op m[2][2]={{dec,inc},{inc,dec}};volatile int a,b;
 Op (*base(void))[2]{a++;return m;}
 int column(void){b++;return 1;}
 int apply(unsigned i,int n){a=b=0;int v=(*(*(base()+i)+column()))(n);return v+10*(a-1)+20*(b-1);}`,
		"assign":      `Op a=inc,b=dec;int apply(unsigned i,int n){Op *p=&a;p=&b;*p=i?dec:inc;return b(n);}`,
		"conditional": `Op a=inc,b=dec;int apply(unsigned i,int n){return (*(i?&b:&a))(n);}`,
		"alias":       `Op a=dec,b=inc;int apply(unsigned i,int n){Op *p=&a;p=i?&a:&b;return (*p)(n);}`,
		"slotMember": `Op a=inc,b=dec;struct S{union{Op *p;int other;};};struct S s[2]={{.p=&a},{.p=&b}};
 int apply(unsigned i,int n){return (*s[i].p)(n);}`,
		"copy": `struct S{unsigned char h;union{long wide;struct{unsigned a:3,b:5;Op m[2][2];};};unsigned char t;};
 struct S copy(struct S s){s.b++;return s;}
 int apply(unsigned i,int n){struct S x=copy((struct S){.h=3,.wide=1,.a=3,.b=1,.m={{inc,dec},{dec,inc}},.t=7});return x.m[i][0](n)+x.a+x.b+x.h+x.t-15;}`,
		"static":              `Op a[2][2]={{inc,dec},{dec,inc}};Op (*p)[2]=&*(a+1);int apply(unsigned i,int n){return (*p)[1-i](n);}`,
		"erased":              `typedef void(*Raw)(void); Raw table[2]={(Raw)inc,(Raw)dec}; int apply(unsigned i,int n){return ((Op)*(table+i))(n);}`,
		"matrixAlias":         `Op m[2][2]={{dec,inc},{inc,dec}};typedef Op Row[2]; Row *rows[2]={m,m+1};int apply(unsigned i,int n){Row *(*p)[2]=&rows;return (*(*p)[i])[1](n);}`,
		"cancelled":           `int apply(unsigned i,int n){void *p=0;Op a[2]={inc,dec};return _Generic(&*p,void *:(&*a)[i](n),default:0);}`,
		"implicitTable":       `int apply(unsigned i,int n){return *(__func__+i)==(i?'p':'a') ? n+1-2*i:0;}`,
		"indexEffects":        `Op m[2][2]={{dec,inc},{inc,dec}}; int apply(unsigned i,int n){unsigned j=i,k=1;int r=(*(*(m+j++)+k++))(n);return r+10*(j-i-1)+20*(k-2);}`,
		"unknownRow":          `Op a[2]={inc,dec};int apply(unsigned i,int n){Op (*p)[]=&a;return (*p)[i](n);}`,
		"compositeRow":        `Op a[2]={inc,dec};int apply(unsigned i,int n){Op (*p)[]=&a;return (i?p:&a)[0][i](n);}`,
		"factory":             `typedef Op (*Get)(unsigned); Op choose(unsigned i){return i?dec:inc;}Get get(void){return choose;} int apply(unsigned i,int n){return get()(i)(n);}`,
		"memberAlias":         `struct A{int head; union{struct{int x;Op m[2][2];};long alt;};};struct A obj={.m={{inc,dec},{dec,inc}}}; Op *p=&obj.m[0][0];int apply(unsigned i,int n){return p[i](n);}`,
		"xdata":               `[[djnz51::xdata]] volatile Op m[66][2]; int apply(unsigned i,int n){m[64+i][1]=i?dec:inc;return 1[*(m+i+64)](n);}`,
		"factoryRow":          `typedef Op Row[2];Row m[2]={{inc,dec},{dec,inc}};Row *get(unsigned i){return &m[i];}Row *(*selectRow)(unsigned)=get;int apply(unsigned i,int n){return (*selectRow(i))[0](n);}`,
		"rowParameter":        `typedef Op Row[2];Row m[2]={{inc,dec},{dec,inc}};int call(Row *r,int n){return 0[*r](n);} int apply(unsigned i,int n){return call(i+m,n);}`,
		"recordIndex":         `struct S{union{Op f;long other;};};struct S a[2]={{.f=inc},{.f=dec}};int apply(unsigned i,int n){return i[a].f(n);}`,
		"memberTemp":          `struct S{union{Op f[2];long other;};};struct S get(void){return (struct S){.f={inc,dec}};}int apply(unsigned i,int n){return get().f[i](n);}`,
		"forward":             `struct S;typedef struct S *Ptr; struct S{struct S *next;Op f;};struct S a[2]={{0,inc},{0,dec}}; int apply(unsigned i,int n){Ptr p=&a[i];return p->f(n);}`,
		"staticIndexedMember": `struct S{int pad;union{Op f[2];long other;};};struct S a[2]={[1]={.f={inc,dec}}};Op *p=&a[1].f[0]; int apply(unsigned i,int n){return p[i](n);}`,
		"crossPage":           `Op const m[66][2]={[64]={inc,dec},[65]={dec,inc}};int apply(unsigned i,int n){return (*(*(m+64+i)))(n);}`,
		"write":               `Op m[2][2]={{dec,dec},{inc,inc}}; int apply(unsigned i,int n){unsigned j=i;(*(*(m+j++)+1))=i?dec:inc;return m[i][1](n)+j-i-1;}`,
	} {
		t.Run(name, func(t *testing.T) { checkFrontendProgram(t, operators+body, []byte{42, 40}) })
	}
}

func TestEquivalentCallbackImages(t *testing.T) {
	for _, forms := range [][]string{
		{"m[i][1]", "(*(m+i))[1]", "(*(*(m+i)+1))", "1[m[i]]", "(**&m[i][1])", "(*(1+*(i+m)))"},
		{"m[0][1]", "(*m)[1]", "(*(*m+1))"},
	} {
		var ref Output
		for k, form := range forms {
			src := operators + `Op m[2][2]={{dec,inc},{inc,dec}};
int apply(unsigned i,int n){return ` + form + `(n);}
volatile unsigned char sample,response;
void main(void){for(;;)response=apply(sample&1,41);}`
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatalf("%s: %v", form, err)
			}
			if k == 0 {
				ref = out
			} else if !maps.Equal(out.Image, ref.Image) {
				t.Errorf("%s uses %d bytes, expected the same image as %s (%d bytes)", form, len(out.Image), forms[0], len(ref.Image))
			}
		}
	}
}

func TestFrontendCheckedPlans(t *testing.T) {
	checkFrontendProgram(t, operators+`
 struct S {char text[4];int x;};
 const char rows[][3]={"abc",""};
 [[djnz51::xdata]] struct S a[2]={ {.text="A" "B",.x=2},{.text="C",.x=4} };
 int apply(unsigned i,int n){
 struct S *p=a+i;
 char local[][3]={"x",""};
 int seen=0;
 int x=_Generic(seen++,int:_Generic(i,unsigned:inc,default:dec),default:dec)(n);
 (p++)->x+=x;
 return a[i].x+(p-a)+seen+local[1][2]+rows[1][1]+a[i].text[1];
 }`, []byte{111, 48})
}

func TestFrontendRecursiveMemberStride(t *testing.T) {
	checkFrontendProgram(t, `
 typedef struct Node Node;
 struct Node { Node *next; int value; };
 Node nodes[3];
 int apply(unsigned i, int n) {
    Node *p = nodes;
    nodes->next = &nodes[2-i];
    return p->next - nodes;
 }`, []byte{2, 1})
}

func TestIndexedScalarStorage(t *testing.T) {
	for _, form := range []string{"x", "*&x", "*&*&x", "*(&x+0)", "(&x)[0]", "0[&x]"} {
		t.Run(form, func(t *testing.T) {
			checkFrontendProgram(t, `static unsigned x;
   int apply(unsigned i,int n){x=n; `+form+`+=i+1; return x;}`, []byte{42, 43})
		})
	}
	checkFrontendProgram(t, `unsigned char bump(unsigned char n){
    (&n)[0]++; return n;
 }
 int apply(unsigned i,int n){
    volatile unsigned x=n;
    unsigned j=0;
    (&x)[j++]+=i;
    return bump(*&x)+j;
 }`, []byte{43, 44})
}

func TestIndexedRecordAddresses(t *testing.T) {
	for _, expr := range []string{"(&a[i++])[1]", "1[&a[i++]]", "(*(&a[i++]+1))", "(&a[i++ + 2])[-1]", "(a+i++)[1]"} {
		t.Run(expr, func(t *testing.T) {
			checkFrontendProgram(t, `
struct S{unsigned char x,y;};
int apply(int i,int n){
 struct S a[4]={{1,2},{3,4},{5,6},{7,8}};
 `+expr+`.y+=n;
 return 10*i+a[0].y+a[1].y*2+a[2].y;
}`, []byte{108, 77})
		})
	}
	checkFrontendProgram(t, `
int apply(int i,int n){
 volatile int guard=0;
 if(guard)return *(&n-1);
 return n+i;
}`, []byte{41, 42})
}

func TestDiscardedResults(t *testing.T) {
	checkFrontendProgram(t, `
struct S{int x;};
int calls;
struct S make(void){struct S s={++calls};return s;}
int write(int i){++calls;if(i)return 42;}
int apply(int i,int n){
 calls=0;
 make(); (void)make(); write(i);
 return (int)(make(),calls);
}`, []byte{4, 4})
}

func TestPointerTruthConversions(t *testing.T) {
	checkFrontendProgram(t, `
int object;
static int *const alias=&object;
_Bool present=&object, absent=(int*)0;
_Bool truth(int *p){return p;}
int take(_Bool b){return b;}
int apply(int i,int n){
 int *p=i?&n:0;
 _Bool a=&n,b=p;
 if(!a || !present || absent || !take(alias)) return 99;
 a=p;
 return a+2*b+4*truth(p)+8*take(p)+16*take(&n);
}`, []byte{16, 31})
}

func TestTableArrayExpressions(t *testing.T) {
	checkFrontendProgram(t, `
static const char t[][2][3]={{"A","BC"},{"D","EF"}};
const unsigned char bytes[]={256,257,-1};
int apply(int i,int n){
 static const char (*name)[sizeof __func__]=&__func__;
 if((*name)[1]!='p')return 0;
 static const char local[1][2][3]={{"G","HK"}};
 return t[i][1][0]+local[0][1][i]+bytes[i]+(bytes[2]==255)+(sizeof t==12)
 +((*&__func__)[0]=='a')+((*&"xyz")[i]=='x');
}`, []byte{142, 148})
}

func TestVariadicMemberCursors(t *testing.T) {
	checkFrontendProgram(t, `
#include <stdarg.h>
struct S{va_list ap;};
int readargs(int n,...){
 struct S s, *p=&s;
 va_list other[1];
 va_start(s.ap,n);
 va_copy(other[0],p->ap);
 int x=va_arg((*p).ap,int);
 int y=va_arg(other[0],int);
 va_end(other[0]); va_end(p->ap);
 return x+y;
}
int apply(int i,int n){return readargs(1,n+i);}
`, []byte{82, 84})
}
