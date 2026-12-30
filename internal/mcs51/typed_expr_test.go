package mcs51

import (
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestTaggedCasts(t *testing.T) {
	const src = `
 typedef unsigned int uintptr_t;
 volatile unsigned char command,sample,response;
 unsigned int value=0x1234;
 uintptr_t bits(unsigned int *p){return (uintptr_t)p;}
 void main(void){
 while(1){
 if(command==3){while(1){}}
 uintptr_t n=bits(&value);
 unsigned int *p=(unsigned int*)n;
 unsigned char *bytes=(unsigned char*)p;
 response=(n>>8)+bytes[sample&1]+(*p==value);
 }
 }`
	prog, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"DATA", "IDATA", "XDATA"} {
		t.Run(space, func(t *testing.T) {
			out, err := compilePlaced(prog, false, map[string]string{"value": space})
			if err != nil {
				t.Fatal(err)
			}
			tag := byte(255)
			if space == "XDATA" {
				tag = 254
			}
			runStorage(t, src, out, []byte{0, 1}, []byte{tag + 0x35, tag + 0x13})
		})
	}
}

func TestIntegerAddressConstants(t *testing.T) {
	checkComposition(t, `
 volatile unsigned char *port=(volatile unsigned char *)0xfe80;
 `, `
 volatile unsigned char *p=(volatile unsigned char *)(0xfe80u+i);
 *p=11+i;
 response=port[i]+((unsigned int)p>>8);
 `, []byte{9, 10, 11, 12})
}

func TestMutableCallbacks(t *testing.T) {
	checkComposition(t, `
 typedef int (*Op)(int);
 int plus(int x){return x+11;}
 int twice(int x){return x*2;}
 int (*choose(unsigned i))(int){return i&1?plus:twice;}
 static int (*ops[2])(int)={twice,plus};
 int apply(Op f,int x){return f(x);}
 `, `
 Op a[]={plus,twice};
 ops[i&1]=choose(i);
 a[0]=ops[i&1];
 response=choose(i)(i)+a[0](i)+apply(ops[i&1],i);
 `, []byte{0, 36, 12, 42})
}

func TestRowPointers(t *testing.T) {
	checkComposition(t, `
 int matrix[2][3]={{1,2,3},{4,5,6}};
 int (*start)[3]=matrix;
 int get(int (*a)[3],int i){return a[i][2]+sizeof *a;}
 `, `
 int (*p)[3]=matrix;
 p+=i&1;
 response=get(start,i&1)+(*p)[1]+sizeof p[0];
 `, []byte{17, 23, 17, 23})
}

func TestMemberArraysExtended(t *testing.T) {
	checkComposition(t, `
 struct P {int x,y;};
 struct Grid {char name[5];int m[2][3];struct P v[2];int *slots[2];};
 int x=7,y=9;
 struct Grid g={"abc",{{1,2,3},{4,5,6}},{{1,2},{3,4}},{&x,&y}};
 `, `
 struct Grid a={.name="xyz",.m[1][2]=8,.v[1].y=3,.slots={&y,&x}};
 unsigned j=i&1;
 struct P pt=g.v[j];
 a.v[0]=pt;
 response=g.name[0]-'a'+a.name[2]-'z'+a.name[4]+g.m[j][2]+a.m[1][2]+a.v[0].y+*g.slots[j]+*a.slots[j]+sizeof g.m[1];
 `, []byte{35, 40, 35, 40})
}

func TestNestedValues(t *testing.T) {
	checkComposition(t, `
 struct P{int x,y;};
 struct Line{int n;struct P start,end;};
 struct P b=(struct P){3,8};
 struct P get(struct Line *p){struct P a=p->start;p->end=a;return a;}
 `, `
 struct Line l={1,{5,7},{0,0}};
 struct P *q=&l.start;
 struct P a=get(&l);
 int v=(i&1?a:b).x;
 response=v+(a=b).y+q->x+l.end.y;
 `, []byte{23, 25, 23, 25})
}

func TestCallbackLinks(t *testing.T) {
	checkComposition(t, `
 typedef int (*Op)(int);
 int a(int x){return x+2;}
 int b(int x){return x+3;}
 Op f=a;
 Op *global=&f;
 void set(Op *p,Op value){*p=value;}
 int apply(Op op,int x){return op(x);}
 typedef int (*Apply)(Op,int);
 `, `
 Op local=a;
 Op *q=&local;
 set(q,b);
 *global=i&1?a:b;
 Apply call=apply;
 response=local(i)+(*q)(i)+f(i)+call(a,i);
 `, []byte{11, 14, 19, 22})
}

func TestCallbackFieldsExtended(t *testing.T) {
	checkComposition(t, `
 typedef int (*Op)(int);
 int a(int x){return x+2;}
 int b(int x){return x+3;}
 union Action {Op fn;Op other;unsigned raw;};
 struct Table {Op ops[2];};
 union Action u={.fn=a};
 struct Table t={{a,b}};
 `, `
 u.other=t.ops[i&1];
 response=u.fn(i)+t.ops[0](i);
 `, []byte{4, 7, 8, 11})
}

func TestRowDecay(t *testing.T) {
	checkComposition(t, `
 int m[2][3]={{1,2,3},{4,5,6}};
 int head(int *a){return *a;}
 `, `
 int (*p)[3]=m;
 int (*q)[3]=&m[i&1];
 response=head(p[i&1])+(q-p);
 `, []byte{1, 5, 1, 5})
}

func TestRowDecayWithStride(t *testing.T) {
	checkComposition(t, `
 typedef int (*Row)[3];
 struct D {int a[2][3];};
 struct D d={{{1,2,3},{4,5,6}}};
 int get(Row r){return r[0][1];}
 int last(int n,int (*x)[n]){return x[1][n-1]+sizeof *x;}
 `, `
 Row p=d.a;
 int (*q)[3]=p+(i&1);
 response=get(p+(i&1))+get(d.a)+last(3,p)+(q-p);
 `, []byte{16, 20, 16, 20})
}

func TestAddressViews(t *testing.T) {
	checkComposition(t, `
 struct P{int x;};
 struct Line{int n;struct P start;};
 struct Line l={3,{5}};
 struct P *p=&l.start;
 `, `
 const int *v=&l.n;
 int *q=(int*)v;
 *q=i;
 unsigned char *bytes=(unsigned char*)&l;
 response=bytes[0]+p->x+(i?(struct P){2}:l.start).x;
 `, []byte{10, 8, 9, 10})
}

func TestDeepPointerSlots(t *testing.T) {
	checkComposition(t, `
 typedef int *Ptr;
 typedef Ptr *Slot;
 int a=7,b=9;
 Ptr base=&a;
 Slot slot=&base;
 int ***root=&slot;
 int get(int ***r){return r[0][0][0];}
 void set(int ****s,int *v){***s=v;}
 `, `
 int ****r=&root;
 set(r,i&1?&b:&a);
 Slot q=*root;
 ++***root;
 response=get(root)+**q+****r;
 `, []byte{24, 30, 27, 33})
}

func TestIndexedCallbackAlias(t *testing.T) {
	checkComposition(t, `
 typedef int (*Op)(int);
 int inc(int x){return x+1;}
 int dec(int x){return x-1;}
 void replace(Op *slot,Op f){*slot=f;}
 `, `
 Op ops[2]={inc,inc};
 Op *p=&ops[i&1];
 replace(p,dec);
 response=ops[0](10)+(*p)(10);
 `, []byte{18, 20, 18, 20})
}

func TestLiteralBytes(t *testing.T) {
	checkComposition(t, `
 const unsigned char text[]=u8"\u00b5" "\101";
 _Static_assert('AB'==0x4142,"packed characters");
 _Static_assert('\377\377'==-1,"signed multichar");
 `, `response=text[i];`, []byte{0xc2, 0xb5, 65, 0})
}

func TestArrayAliases(t *testing.T) {
	checkComposition(t, `
 typedef int Row[3];
 typedef Row Matrix[2];
 typedef unsigned char *Bytes;
 struct Display {Row pixels[2];};
 Matrix matrix={{1,2,3},{4,5,6}};
 int first(Row *p,int j){return p[j][0];}
 int last(Row p){return p[2];}
 `, `
 auto Row *rows=matrix;
 struct Display d={.pixels[1][2]=7};
 Bytes b=(Bytes)&matrix[0][0];
 response=first(rows,i&1)+last(rows[i&1])+sizeof(Row)+sizeof(Matrix)+d.pixels[1][2]+b[0];
 `, []byte{30, 36, 30, 36})
}
