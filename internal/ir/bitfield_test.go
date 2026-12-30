package ir

import (
	"slices"
	"testing"
)

func TestBitFieldValues(t *testing.T) {
	p := mustParseIR(t, `
 struct Status {
     _Bool ready : 1;
     unsigned channel : 3;
     signed delta : 4;
     unsigned count : 10, : 2, mode : 4;
     unsigned : 0;
     int low : 5;
     unsigned tail;
 };
 static_assert(sizeof(struct Status)==6);
 struct Status s={256,7,-3,1023,13,-15,1234};
 int before, after, negative, promoted, sign, narrowed;
 unsigned saved;
 void main(void) {
     before=s.channel++;
     promoted=s.channel-1<0;
     sign=s.delta;
     negative=(s.low=31);
     narrowed=(s.channel=10);
     s.ready=256;
     saved=s.count++;
     after=s.mode + s.channel + s.count + s.delta + s.tail + s.ready;
 }
 `)
	if got := p.Initial["s"]; !slices.Equal(got, []byte{0xdf, 0xff, 0xd3, 0x11, 0xd2, 0x04}) {
		t.Fatalf("initial bytes %x", got)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]uint64{"before": 7, "promoted": 1, "sign": 65533, "negative": 65535, "narrowed": 2, "saved": 1023, "after": 1247, "s.ready": 0xd5, "s.count": 0xd000} {
		if got := m.mem[name]; got != want {
			t.Errorf("%s=%x want %x", name, got, want)
		}
	}
}

func TestBitFieldNeighbors(t *testing.T) {
	p := mustParseIR(t, `
 struct Part { unsigned char a:4, b:4; };
 struct Container { unsigned char tag; struct Part inner; };
 struct Container c;
 int result;
 unsigned update(void){c.inner.b=9;return 3;}
 void set(struct Container *p){p->inner.a+=update();}
 void main(void){
     struct Part local={.b=6};
     c.inner.a=1;
     set(&c);
     result=c.inner.b*100 + c.inner.a*10 + local.b + local.a;
 }
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 946 {
		t.Fatal(m.mem)
	}
}

func TestBitFieldVolatileUpdate(t *testing.T) {
	p := mustParseIR(t, `
 struct Flags { unsigned x:3; volatile unsigned y:5; };
 struct Flags flags={7,1};
 void main(void){++flags.y;}
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.trace, []access{{"flags.x", false, 15}, {"flags.x", true, 23}}) {
		t.Fatal(m.trace)
	}
}

func TestInvalidBitFields(t *testing.T) {
	for _, member := range []string{"unsigned x:0", "unsigned x:-1", "_Bool x:2", "unsigned x:17", "unsigned char x:9", "int x:a", "int x:", "int x:1, x:2", "unsigned char *x:1", "_Alignas(1) unsigned x:1"} {
		if _, err := Parse([]byte("int a; struct S {" + member + ";}; void main(void){}")); err == nil {
			t.Errorf("accepted %q", member)
		}
	}
}

func TestBitFieldIndexedUpdates(t *testing.T) {
	p := mustParseIR(t, `
 struct Sample {
    unsigned char id;
    signed int signal:12;
    unsigned int quality:4;
 };
 struct Sample samples[2]={{1,-16,5},{2,-128,12}};
 int i,first,second,check;
 void main(void){
    first=samples[i++].signal++;
    second=++samples[i++].quality;
    check=samples[0].signal + samples[1].signal + samples[0].quality;
 }
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["i"] != 2 || m.mem["first"] != 0xfff0 || m.mem["second"] != 13 || m.mem["check"] != 0xff76 {
		t.Fatal(m.mem, m.arrays)
	}
}

func TestBitFieldFullWidth(t *testing.T) {
	p := mustParseIR(t, `
 struct S { signed int x:16; unsigned y:16; unsigned :2; unsigned z:6; };
 static_assert(sizeof(struct S)==5);
 struct S s={-32767,65535U,16};
 int a,b,c;
 void main(void){ a=s.x<0; b=s.y>0; ++s.y; c=s.z; }
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["a"] != 1 || m.mem["b"] != 1 || m.mem["c"] != 16 || m.mem["s.y"] != 0 {
		t.Fatal(m.mem)
	}
}

func TestBitFieldLayoutDiagnostics(t *testing.T) {
	const declarations = `
 struct Child { unsigned x: 3, y:5; };
 struct Parent { unsigned char first; struct Child flags; unsigned z:1; unsigned :0; unsigned tail:1; };
 struct Parent p;
 struct Child array[2];
 `
	mustParseIR(t, declarations+`
 static_assert(sizeof(struct Parent)==4);
 static_assert(__djnz51_offsetof(struct Parent,flags)==1);
 static_assert(sizeof(p.flags.x+1)==2);
 static_assert(sizeof(+p.flags.x)==2);
 static_assert(sizeof((int)p.flags.y)==2);
 void main(void){}
 `)
	for _, expr := range []string{"sizeof(p.flags.x)", "sizeof((p.flags.y))", "sizeof(array[1].x)", "__djnz51_offsetof(struct Parent, flags.x)"} {
		if _, err := Parse([]byte(declarations + "int size=" + expr + "; void main(void){}")); err == nil {
			t.Errorf("accepted %q", expr)
		}
	}
}
