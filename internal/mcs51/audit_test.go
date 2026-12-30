package mcs51

import "testing"

func TestCallbackFactories(t *testing.T) {
	checkComposition(t, `
 typedef int Operation(int);
 typedef Operation *(*Factory)(void);
 int inc(int x){return x+1;}
 int dec(int x){return x-1;}
 Operation *up(void){return inc;}
 Operation *down(void){return dec;}
 int apply(Factory make,int x){Operation *op=make();return op(x)+make()(x);}
 `, `
 Factory make=i&1?up:down;
 response=apply(make,i+1);
 `, []byte{0, 6, 4, 10})
}

func TestPointerResultComposition(t *testing.T) {
	checkComposition(t, `
 int a[2][3]={{1,2,3},{4,5,6}};
 int *p=a[0];
 int **slot(void){return &p;}
 int (*row(void))[3]{return a;}
 int **slots[2]={&p,&p};
 struct S{int (*r)[3];};
 struct S g={a};
 `, `
 struct S s={a+1};
 int **q[2]={slot(),&p};
 int *x=a[0]+1;
 response=row()[i&1][2]+s.r[0][1]+g.r[0][0]+**slot()+**slots[i&1]+**q[0]+*--x;
 `, []byte{13, 16, 13, 16})
}

func TestAggregateCompositionAudit(t *testing.T) {
	checkComposition(t, `
 typedef struct A A;
 struct B;
 int show(const struct B *p);
 struct A {struct B *other;};
 struct B {struct {int x,y;};A *other;};
 int show(const struct B *p){return p->x;}
 `, `
 struct B a={2,3,0},b={5,6,0};
 A link={&a};
 int prev=show(link.other);
 int val=(i&1?a:b).y;
 int x=(i++,a=b).x;
 response=prev+val+x+i;
 `, []byte{14, 12, 16, 14})
}

func TestCapturedVLATypedef(t *testing.T) {
	checkComposition(t, "", `
 unsigned n=(i&3)+1;
 typedef unsigned char R[n++];
 R a,b;
 a[0]=n;
 b[i]=a[0]+1;
 response=sizeof(R)+sizeof a+sizeof b+b[i]+n;
 `, []byte{8, 13, 18, 23})
}

func TestGenericPointersAndAddressConstants(t *testing.T) {
	checkComposition(t, `
 int a[3]={1,2,3};int *end=&a[3];int *null=(2-2);char *s="abcd";
 `, `
 int *v[2]={a,a+1};
 int *z=(int)(3-3);
 response=_Generic(&a,int (*)[3]:1,default:0)+_Generic(v[0],int *:2,default:0)+(end-a)+(z==null)+s[i];
 `, []byte{104, 105, 106, 107})
}

func TestFullPageEndPointer(t *testing.T) {
	checkComposition(t, `
 static const unsigned char page[256]={0};
 const unsigned char *end=page+256;
 `, `
 const unsigned char *p=&page[256];
 response=(end-page==256)+(p-page==256)*2;
 `, []byte{3, 3, 3, 3})
}

func TestPointerUpdateAndField(t *testing.T) {
	checkComposition(t, `
 int m[2][3]={{1,2,3},{4,5,6}};
 struct R {int (*row)[3];};
 int *get(void){return m[0];}
 `, `
 struct R r={m};
 int (*s)[3]=r.row;
 int *p=m[0]+2;
 get()[1]=i;
 response=*--p+s[1][0];
 `, []byte{4, 5, 6, 7})
}
