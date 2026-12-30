package mcs51

import (
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func checkComposition(t *testing.T, declarations, body string, want []byte) {
	t.Helper()
	src := "volatile unsigned char command,sample,response;\n" + declarations + "\nvoid main(void){while(1){if(command==3){while(1){}}unsigned i=sample;" + body + "}}"
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 3}, want)
}

func TestQualifiedObjects(t *testing.T) {
	checkComposition(t, `
 static const int limit=17;
 volatile int x;
 int update(volatile int *p){ *p += limit; return *p; }
 `, `
 volatile int *const p=&x;
 *p=i;
 response=update(p)+_Generic(p,volatile int*:1,default:0);
 `, []byte{18, 19, 20, 21})
}

func TestMemberArrays(t *testing.T) {
	checkComposition(t, `
 struct Packet {const unsigned char id; unsigned char data[4]; int tail;};
 struct Packet packet={2,{3,5,7,9},10};
 int get(struct Packet *p,unsigned i){return p->data[i]+p->tail;}
 `, `
 struct Packet copy=packet;
 copy.data[i]+=1;
 response=get(&copy,i)+copy.id;
 `, []byte{16, 18, 20, 22})
}

func TestUnionViews(t *testing.T) {
	checkComposition(t, `
 union Word{unsigned int all; unsigned char bytes[2];};
 struct S {unsigned char n;union Word u;unsigned char tail;};
 `, `
 struct S x={3,{.all=0x201},5};
 x.u.bytes[1]+=i;
 response=x.u.bytes[0]+x.u.bytes[1]+x.n+x.tail;
 `, []byte{11, 12, 13, 14})
}

func TestRecordComposition(t *testing.T) {
	checkComposition(t, `
 struct Point {int x,y;};
 struct Line {int n;struct Point p;};
 struct Line line;
 struct Packet {int n;int data[3];};
 int sum(int *p){return p[0]+p[1]+p[2];}
 `, `
 struct Point a={1,2},b;
 line.p=b=a;
 struct Point c=line.p;
 struct Packet q={1,{2,3,4}};
 q.data[1]+=i;
 response=c.y+b.x+sum(q.data)+sizeof(q.data);
 `, []byte{18, 19, 20, 21})
}

func TestGroupedPointerValues(t *testing.T) {
	checkComposition(t, `
 int a[2],b[2];
 struct S {int n;};struct S s,t;
 int *choose(unsigned i){return i?a:b;}
 `, `
 *(i&1 ? &a[0] : &b[0])=10+i;
 (i&1?a:b)[1]=5;
 ++*(choose(i&1)+1);
 (i&1?&s:&t)->n=i;
 response=*(i&1?a:b)+(i&1?a:b)[1]+(i&1?&s:&t)->n;
 `, []byte{16, 18, 20, 22})
}

func TestStaticPointerValues(t *testing.T) {
	checkComposition(t, `
 int a=5,b=11;
 int *p=&a;
 static int *v[]={&a,&b};
 struct S {int n;};
 struct S *s=&(struct S){9};
 `, `
 int old=*p;
 p=v[i&1];
 response=old+*p+s->n;
 `, []byte{19, 25, 25, 25})
}

func TestCallbackFields(t *testing.T) {
	checkComposition(t, `
 int add(int n){return n+5;}
 int sub(int n){return n-1;}
 typedef int (*Op)(int);
 struct Driver {int (*read)(int);Op other;};
 struct Driver d={add,sub};
 int invoke(struct Driver *p,int n){return p->read(n);}
 `, `
 struct Driver copy=d;
 if(i&1)copy.read=copy.other;
 response=invoke(&copy,i)+d.read(i);
 `, []byte{10, 6, 14, 10})
}

func TestPointerRelocations(t *testing.T) {
	checkComposition(t, `
 const char *text="abcd";
 int numbers[]={7,8,9,10};
 int *second=&numbers[1];
 struct S {volatile int *port; int n;};
 volatile int sink;
 struct S driver={&sink,3};
 void write(struct S *d,int value){d->port[0]=value+d->n;}
 `, `
 write(&driver,second[i%3]);
 response=text[i]+sink;
 `, []byte{108, 110, 112, 111})
}

func TestUnionBits(t *testing.T) {
	checkComposition(t, `
 union Flags{unsigned int all; unsigned int low:3;};
 `, `
 union Flags v={.all=0x1c};
 v.low=i;
 response=v.all;
 `, []byte{24, 25, 26, 27})
}

func TestPostfixBinding(t *testing.T) {
	checkComposition(t, `
 int values[3]={2,4,6};
 int *at(int n){return values+n;}
 `, `
 int *p=values;
 int x=*(p)++;
 int y=*(p++);
 (*(i?&values[0]:&values[1]))++;
 *at(2)=i;
 response=x+y+*p;
 `, []byte{6, 8, 10, 12})
}

func TestUnionPartialInitializer(t *testing.T) {
	checkComposition(t, `
 union Data{int word; unsigned char bytes[2];};
 `, `
 union Data u={.bytes={i}};
 response=u.bytes[0]+u.bytes[1];
 u.bytes[1]=33;
 `, []byte{0, 1, 2, 3})
}

func TestAddressInitRegions(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 int table[3]={8,13,21};
 int *cursor=&table[1];
 const char *letters="abcdef";
 void main(void){
 while(1){
 if(command==3){while(1){}}
 response=*cursor+letters[sample];
 cursor=&table[sample];
 }
 }`
	prog, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"DATA", "IDATA", "XDATA"} {
		t.Run(space, func(t *testing.T) {
			out, err := compilePlaced(prog, false, map[string]string{"cursor": space, "table": space, "letters": space})
			if err != nil {
				t.Fatal(err)
			}
			runStorage(t, src, out, []byte{0, 1, 2, 0}, []byte{110, 106, 112, 118})
		})
	}
}

func TestMemberDecay(t *testing.T) {
	checkComposition(t, `
 struct Buffer{int n;int data[3];};
 int read(struct Buffer *b,unsigned i){
 int *v=b->data+1;
 int *p=&b->data[i];
 return *v+*p+sizeof(b->data);
 }
 `, `
 struct Buffer buf={2,{3,4,5}};
 response=read(&buf,i%3);
 `, []byte{13, 14, 15, 13})
}

func TestCharacterArrayStrings(t *testing.T) {
	checkComposition(t, `
 char buffer[7] = "$00000";
 char shortbuf[2] = "xy";
 char inferred[] = {"a\0" "b"};
 `, `
 char local[] = "ab";
 char *p;
 if (i & 1) p = "ABCD"; else p = "abcd";
 buffer[1] = p[i];
 response = buffer[1] + buffer[6] + sizeof local + sizeof inferred
          + inferred[3] + (shortbuf[1] - 'y') + (local[1] - 'b');
 `, []byte{104, 73, 106, 75})
}
