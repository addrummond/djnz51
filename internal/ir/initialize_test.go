package ir

import (
	"reflect"
	"strings"
	"testing"
)

func TestGlobalInitializers(t *testing.T) {
	p := mustParseIR(t, `
    typedef unsigned char byte;
    typedef struct { byte n; unsigned int count; bool active; } Record;
    union Counter { byte low; unsigned long full; };
    enum { Length = 5 };
    Record a = {.count = 0x3412U, .active = 256};
    Record b = {2, 0x1122};
    union Counter stamp = { .full=0xabcdef12UL };
    [[djnz51::data]] byte data[Length] = { [1+1]=7,8,[0]=99 };
    static const byte tab[Length] = { [4]=20,[0]=45 };
    unsigned long value=-1;
    bool bit=true;
    unsigned int result;
    void main(){
        result=tab[4]+stamp.low+data[2]+a.count+bit;
        stamp.low=0x55;
    }
    `)
	want := map[string][]byte{"a": {0, 0x12, 0x34, 1}, "b": {2, 0x22, 0x11, 0}, "stamp": {0x12, 0xef, 0xcd, 0xab}, "data": {99, 0, 7, 8, 0}, "bit": {1}, "value": {255, 255, 255, 255}}
	if !reflect.DeepEqual(p.Initial, want) {
		t.Fatal(p.Initial)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 20+0x12+7+0x3412+1 || m.mem["value"] != 0xffffffff || m.mem["stamp.full"] != 0xabcdef55 || !reflect.DeepEqual(m.arrays["data"], want["data"]) {
		t.Fatal(m.mem, m.arrays)
	}
}

func TestAutomaticAggregates(t *testing.T) {
	p := mustParseIR(t, `
    typedef union {unsigned long all; unsigned char low;} Word;
    struct S { unsigned char unused; unsigned int value; bool valid; };
    unsigned int sum;
    void main(){
      for(unsigned char i=0;i<3;++i){
        unsigned char bytes[4]={[1]=i,7};
        Word w={.all=0x1100+i};
        struct S s={.value=w.low+bytes[1],.valid=256};
        sum+=s.value+bytes[0]+bytes[2]+s.unused+s.valid;
        bytes[0]=255;
      }
    }
    `)
	f := p.Funcs[0]
	if len(f.Objects) != 3 || f.Objects[0].Size != 4 || !f.Objects[0].Array || !f.Objects[1].Union || f.Objects[1].Size != 4 || f.Objects[2].Size != 4 {
		t.Fatal(f.Objects)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["sum"] != 30 {
		t.Fatal(m.mem)
	}
}

func TestLocalAggregateTrim(t *testing.T) {
	p := mustParseIR(t, `
        union U{char lo; unsigned long full;};
        unsigned char value;
        void main(){union U q; q.lo=3; value=q.lo; char unused[5];}
    `)
	f := p.Funcs[0]
	if len(f.Locals) != 2 || len(f.Objects) != 1 || f.Objects[0].Size != 4 {
		t.Fatal(f)
	}
	p.Funcs[0].Objects[0].Size = 1
	if err := p.Verify(); err == nil {
		t.Fatal("invalid union layout accepted")
	}
}

func TestInitializerDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"char v[2]={[2]=1};", "designator out of bounds"},
		{"char v[1]={1,2};", "too many"},
		{"struct S{int x;}; struct S q={.y=1};", "unknown field"},
		{"union U{char x,y;}; union U u={1,2};", "too many union"},
		{"union U{char x,y;}; struct U bad;", "unknown struct"},
		{"void test(){const char x[3]={};x[0]=1;}", "const local"},
		{"void test(){char v[3]={[4]=1};}", "designator out of bounds"},
	} {
		if _, err := Parse([]byte(tc.src + "void main(){}")); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.src, err)
		}
	}
}

func TestSharedUnion(t *testing.T) {
	const src = `union U {char lo;unsigned int word;}; union U u; char value; void main(){value=u.lo;}void timer(){u.word=300;}`
	vectors := map[int]string{1: "timer"}
	if _, err := ParseUnitsWithInterrupts([]Unit{{Source: []byte(src)}}, vectors); err == nil || !strings.Contains(err.Error(), "must be volatile") {
		t.Fatal(err)
	}
	if _, err := ParseUnitsWithInterrupts([]Unit{{Source: []byte(strings.Replace(src, "union U u", "volatile union U u", 1))}}, vectors); err != nil {
		t.Fatal(err)
	}
}

func TestNestedUnionInitializerCursor(t *testing.T) {
	const types = `
 struct Pair {unsigned char a,b;};
 union U {struct Pair p; unsigned word;};
 struct S {union U u; unsigned char end;};
 `
	for _, tc := range []struct {
		decl string
		want []byte
	}{
		{"union U item={.p.a=5,.word=0x1234,.p.b=6};", []byte{0, 6}},
		{"union U item={.p.a=5,.p.b=6};", []byte{5, 6}},
		{"union U item={.p={1,2}};", []byte{1, 2}},
		{"struct S item={1,2,3};", []byte{1, 2, 3}},
		{"struct S item={.u.p.a=1,2,3};", []byte{1, 2, 3}},
		{"struct Box {struct S data;}; struct Box item={.data.u.word=0x0201,.data.end=3};", []byte{1, 2, 3}},
		{"struct Box {union U data[2];}; struct Box item={.data[0].word=0x0201,.data[1].word=0x0403};", []byte{1, 2, 3, 4}},
		{"union V {unsigned char bytes[2];unsigned word;}; struct A {union V v; unsigned char end;}; struct A item={.v.bytes[1]=2,3};", []byte{0, 2, 3}},
	} {
		t.Run(tc.decl, func(t *testing.T) {
			p := mustParseIR(t, types+tc.decl+"void main(){}")
			if got := p.Initial["item"]; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

// Exercise every sequence of four designators, including selecting a
// member again after writing through the other view of the same bytes.
func TestUnionDesignatorSequences(t *testing.T) {
	const prefix = `
 struct Pair {unsigned char a,b;};
 union U {struct Pair p,q;};
 union U item={`
	choices := []string{".p.a=1", ".p.b=2", ".p={3}", ".q.a=4", ".q.b=5", ".q={6}"}
	for seq := range 6 * 6 * 6 * 6 {
		var entries [4]string
		var want [2]byte
		active := -1
		for i := range entries {
			k := seq % 6
			seq /= 6
			entries[i] = choices[k]
			if active != k/3 || k%3 == 2 {
				want = [2]byte{}
			}
			active = k / 3
			if k%3 == 1 {
				want[1] = byte(k + 1)
			} else {
				want[0] = byte(k + 1)
			}
		}
		src := prefix + strings.Join(entries[:], ",") + "}; void main(){}"
		p := mustParseIR(t, src)
		if got := p.Initial["item"]; !reflect.DeepEqual(got, want[:]) {
			t.Fatalf("%s: got %v want %v", src, got, want)
		}
	}
}

func TestInferredCodeTables(t *testing.T) {
	p := mustParseIR(t, `
unsigned char a[]={2,3},w[]={4,5},escaped[]={6,7};
unsigned char *ptr=escaped;
volatile unsigned char v[]={8,9},i,out;
[[djnz51::xdata]] unsigned char pinned[]={10,11};
void main(void){w[i]=i;out=a[i]+w[i]+v[i]+pinned[i]+escaped[i]+*ptr;}`)
	if len(p.Tables) != 1 || p.Tables[0].Name != "a" || string(p.Tables[0].Data) != "\x02\x03" {
		t.Fatal(p.Tables)
	}
	for _, name := range []string{"w", "v", "pinned", "escaped"} {
		if p.Initial[name] == nil {
			t.Errorf("missing RAM initializer for %s", name)
		}
	}
}
