package ir

import (
	"strings"
	"testing"
)

func TestRecordMemberLayout(t *testing.T) {
	m := newMachine(mustParseIR(t, `
struct Packet {unsigned char tag;union {unsigned char low; unsigned full;}; unsigned char crc;};
struct List {int value; struct List *next;};
struct Message {int length; unsigned char data[];};
static_assert(sizeof(struct Message)==2);
static_assert(__djnz51_offsetof(struct Message,data)==2);
static_assert(sizeof(struct List)==4);
static_assert(sizeof(struct Packet)==4);
static_assert(__djnz51_offsetof(struct Packet,low)==1 && __djnz51_offsetof(struct Packet,full)==1);
static_assert(__djnz51_offsetof(struct Packet,crc)==3);
struct Packet first={1,.full=0x3412,0x56};
struct Packet frames[2]={{2,{3},4},{.full=0x5577,.crc=1}};
struct Message msg={7};
unsigned char readTail(struct Message *s, int i){return s->data[i];}
unsigned a,b,c,e,f;
unsigned get(struct Packet *p){return p->low;}
void main(void) {
    struct Packet x={.full=0x1234};
    struct Packet y={3,7,1};
    a=x.low+y.crc+get(&first);
    b=frames[0].low+frames[1].low+frames[0].crc+first.crc;
    x.low=9;
    c=x.low;
    struct List two={11,0},one={8,&two};
    struct List *link=one.next;
    link->next=&one;
    e=one.next->value+link->next->value;
    f=msg.length;
}
`))
	if _, err := m.run("main"); err != nil || m.mem["a"] != 0x34+1+0x12 || m.mem["b"] != 3+0x77+4+0x56 || m.mem["c"] != 9 || m.mem["e"] != 19 || m.mem["f"] != 7 {
		t.Fatal(err, m.mem)
	}
}

func TestReplacingInitializers(t *testing.T) {
	m := newMachine(mustParseIR(t, `
int grid[][2]={{0x7fff,23},[0]={1}};
struct S {unsigned a:3; unsigned b:4;};
struct S s={7,4,.a=1};
const unsigned char table[]={[0]=0xff,[0]=5};
union U {int a; int b;};
union U u={.a=7,.b=2};
int sum;
void main(){
 int local[2]={1,[0]=2};
 int m[1][2]={{7,4},[0]={5}};
 sum=grid[0][0]+grid[0][1]+local[0]+local[1]+s.a+s.b+table[0]+u.b+m[0][0]+m[0][1];
}
`))
	if _, err := m.run("main"); err != nil || m.mem["sum"] != 1+2+1+4+5+2+5 {
		t.Fatal(err, m.mem)
	}
}

func TestRecordMemberConstraints(t *testing.T) {
	for _, tc := range [][2]string{
		{"struct S{int n;int *items[];};struct S s;int x=sizeof s.items;", "incomplete"},
		{"struct S{int n;struct T items[];};", "incomplete"},
		{"struct S{int n;int *items[];int x;};", "must be last"},
		{"struct S{int n;int *items[];};struct S s={1,{0}};", "too many"},
		{"struct S{_Alignas(2) int (*fn)(void);};", "alignment"},
		{"struct S{int (*fn)(void):1;};", "invalid callback member"},
		{"static struct T s;struct T{int x;};", "incomplete"},
		{"struct T s;int a[sizeof s];struct T{int x;};", "incomplete"},
		{"struct S{struct S self;};", "incomplete"},
		{"struct S{int x:sizeof(struct S);};", "incomplete"},
		{"struct S{int n; char tail[];};struct T{struct S s;};", "flexible array"},
		{"struct S{int a[];};", "flexible array"},
		{"union S{int a; int tail[];};", "flexible array"},
		{"struct S{int a; int tail[]; int b;};", "must be last"},
		{"struct S{int a; int tail[];}; struct S items[3];", "expected an integer or struct array"},
		{"struct S{int a; int tail[];}; struct S item={1,2};", "too many"},
		{"struct S{int a;union {int a;int b;};};", "duplicate field"},
		{"struct S{union {int a;int b;};int a;};", "duplicate field"},
		{"struct S{int a; union {int x; int y;};};struct S s={1,2,3};", "too many"},
		{"struct S{struct S *p;}; void f(){struct S x; int v; x.p=&v;}", "incompatible struct pointer"},
	} {
		if _, err := Parse([]byte(tc[0] + "void main(){}")); err == nil || !strings.Contains(err.Error(), tc[1]) {
			t.Errorf("%s: %v", tc[0], err)
		}
	}
}

func TestVolatileRecordParameter(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 struct S{int x;};
 int sum(volatile struct S s){s.x++;return s.x+s.x;}
 int result;
 void main(void){struct S s={20};result=sum(s);}`))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	// The local copy is initialized, incremented, then read twice.
	if m.mem["result"] != 42 || len(m.trace) != 5 {
		t.Fatalf("result %d, accesses %v", m.mem["result"], m.trace)
	}
	for k, v := range m.trace {
		if v.write != (k == 0 || k == 2) || v.value != []uint64{20, 20, 21, 21, 21}[k] {
			t.Fatal(m.trace)
		}
	}
}
