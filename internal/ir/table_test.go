package ir

import (
	"strings"
	"testing"
)

func TestExternalTables(t *testing.T) {
	p, err := ParseUnits(pair(`
	extern const char a[];
	extern const char rows[][3];
	unsigned char get(const char *p){return p[2];}
	int result;
	void main(){ result=get(a)+rows[1][2]+rows[0][1]; }
	`, `
	extern const char a[];
	const char const a[]={ [2]=42, 9 };
	static_assert(sizeof(a)==4);
	const char rows[][3]={{1},{2,3,4}};
	static_assert(sizeof(rows)==6);
	`))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if got := m.mem["result"]; got != 46 {
		t.Fatalf("got %d want 46", got)
	}
}

func TestStringTables(t *testing.T) {
	m := newMachine(mustParseIR(t, `
	const char text[]="A\x97" "\0B";
	static_assert(sizeof(text)==5);
	const char pair[2]={"AB",};
	int result;
	void main(){result=text[1]+text[2]+text[3]+text[4]+pair[1];}
	`))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if got := m.mem["result"]; got != 0x97+2*'B' {
		t.Fatal(got)
	}
}

func TestTableBounds(t *testing.T) {
	for _, tc := range []struct{ decl, other, want string }{
		{"extern const char a[]; static_assert(sizeof(a));", "", "incomplete"},
		{"const char a[]={};", "", "empty"},
		{"const char a[1]=\"ab\";", "", "string too long"},
		{"const char a[255][256]={};", "", "table size"},
		{"extern const char a[2];", "const char a[]={1,2,3};", "conflicting"},
		{"extern const char a[][3];", "const char a[3][2]={};", "conflicting"},
	} {
		src := tc.decl + "void main(){}"

		if _, err := ParseUnits(pair(src, tc.other)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v want %s", src, err, tc.want)
		}
	}
}

func TestMissingTable(t *testing.T) {
	if _, err := Parse([]byte("extern const char a[]; char x; void main(){x=a[0];}")); err == nil || !strings.Contains(err.Error(), "unresolved table") {
		t.Fatal(err)
	}
}

func TestConstantPlacement(t *testing.T) {
	p, err := ParseUnits(pair(`
extern const unsigned a[];
[[djnz51::xdata]] extern const unsigned b[];
[[djnz51::idata]] extern const signed char c[];
const unsigned scalar=17;
const unsigned *const refs[]={&a[1],&b[0]};
struct Entry{unsigned x; volatile unsigned y;};
const struct Entry entry={1,2};
const unsigned dead=42;
const unsigned *const unused[]={&dead};
unsigned result;
void main(void){
static const unsigned long local[]={10,11};
result=scalar+*refs[0]+*refs[1]+c[1]+local[0]+entry.y;
}`, `
const unsigned a[]={1,0x1234};
const unsigned b[]={2,3};
const signed char c[]={3,-1};
`))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 17+0x1234+2-1+10+2 {
		t.Fatal(err, m.mem)
	}
	if len(p.Tables) != 3 || len(m.tables["refs"]) != 4 || len(m.tables["a"]) != 4 || len(p.Initial["entry"]) != 4 || len(p.Initial["b"]) != 4 || len(p.Initial["c"]) != 2 {
		t.Fatal(p.Tables, p.Initial)
	}
}

func TestEvaluateConstantRecordTable(t *testing.T) {
	p := mustParseIR(t, `
struct Item { unsigned char tag; unsigned long value; };
const struct Item table[]={{1,0x12345678UL},{2,0x98765432UL}};
unsigned long get(unsigned i){return table[i].value;}
volatile unsigned long result;
void main(void){result=get(1);}
`)
	q, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(q)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 0x98765432 || len(q.Tables) != 0 {
		t.Fatal(err, m.mem, q.Tables)
	}
}

func TestMultiPageExtern(t *testing.T) {
	p, err := ParseUnits(pair(`
 extern const unsigned char image[];
 const unsigned char *start=&image[511];
 unsigned result;
 unsigned read(const unsigned char *p){return p[1];}
 void main(void){result=start[1]+read(image+510)+image[300];}
 `, `
 const unsigned char image[513]={[300]=2,[511]=4,[512]=8};
 `))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 14 {
		t.Fatal(m.mem, err)
	}
}

func TestLargeInternalRAMArraysRejected(t *testing.T) {
	for _, src := range []string{
		"[[djnz51::idata]] unsigned char a[257];",
		"[[djnz51::data]] const unsigned a[129]={1};",
		"[[djnz51::idata]] const unsigned char a[257]={1};",
	} {
		if _, err := Parse([]byte(src + "void main(void){}")); err == nil || !strings.Contains(err.Error(), "256") {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestTentativeTables(t *testing.T) {
	p, err := ParseUnits(pair(`
extern const char rows[][3];
static const unsigned char zero[2];
static const unsigned char data[2];
static const unsigned char data[]={1,42};
static const unsigned char data[2];
unsigned result;
void main(void) {
	static const unsigned char local[2];
	result = zero[1] + rows[0][2] + local[1] + data[1];
}`, `
const char rows[][3];
`))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 42 || len(m.tables["rows"]) != 3 || len(p.Tables) != 4 {
		t.Fatal(err, m.mem, p.Tables)
	}
	for _, src := range []string{
		"static const char a[]; void main(void){}",
		"void main(void){static const char a[];}",
	} {
		if _, err := Parse([]byte(src)); err == nil || !strings.Contains(err.Error(), "incomplete") {
			t.Errorf("%s: got %v", src, err)
		}
	}
}

// A wrapper forwards an immutable command stream. The
// command determines the operation, while its operand and exits are live.
func TestTableLoopRuntimeBranches(t *testing.T) {
	p := mustParseIR(t, `
        volatile unsigned char input, output, reads;
        unsigned char step(unsigned char n) { ++reads; return n + input; }
        unsigned char decode(const char *p) {
            unsigned char n=0;
            while (*p) {
                char op=*p++;
                if (op=='a') n=step(n);
                else if (op=='b') {
                    if (n>10) return 42;
                    for (unsigned char j=0;j<input;j++) n++;
                } else n=99;
            }
            return n;
        }
        unsigned char wrapper(const char *p) {return decode(p);}
        void main(void){output=wrapper("aba");}
    `)
	q, _ := p.SpecializeTables(nil)
	if q == p {
		t.Fatal("missed constant command loop")
	}
	for _, f := range q.Funcs {
		for _, i := range f.Code {
			if i.Op == OpLookup {
				t.Fatal("runtime command fetch")
			}
		}
	}
	for _, program := range []*Program{p, q} {
		for n := 0; n < 256; n++ {
			m := newMachine(program)
			m.mem["input"] = uint64(n)
			if _, err := m.run("main"); err != nil {
				t.Fatal(err)
			}
			want, reads := uint64(42), uint64(1)
			if n <= 10 {
				want, reads = uint64(n*3), 2
			}
			if m.mem["output"] != want || m.mem["reads"] != reads {
				t.Fatalf("input %d: %v", n, m.mem)
			}
		}
	}
}

func TestTableLoopVariableOffset(t *testing.T) {
	p := mustParseIR(t, `
        volatile unsigned char input,output;
        int scan(const char *s) {int n=0;while(*s++) n++;return n;}
        void main(void){output=scan("abc"+(input&1));}
    `)
	q, _ := p.SpecializeTables(nil)
	for _, program := range []*Program{p, q} {
		for n := uint64(0); n <= 1; n++ {
			m := newMachine(program)
			m.mem["input"] = n
			if _, err := m.run("main"); err != nil {
				t.Fatal(err)
			}
			if m.mem["output"] != 3-n {
				t.Fatalf("input %d: %v", n, m.mem)
			}
		}
	}
}

func TestLinkedScalarConstants(t *testing.T) {
	use := Unit{Name: "user.c", Source: []byte(`
extern const unsigned rate;
extern const float gain, offset;
unsigned main(void) { return (unsigned)(rate * gain + offset); }
`)}
	def := Unit{Name: "settings.c", Source: []byte(`
const unsigned rate = 6 * 7;
const float gain = 1.5f, offset = 0;
`)}
	for _, units := range [][]Unit{{use, def}, {def, use}} {
		p, err := ParseUnits(units)
		if err != nil {
			t.Fatal(err)
		}
		if p.RuntimeSource != nil || len(p.Tables) != 0 {
			t.Fatal("folded calculation retained floating-point helpers or constant storage")
		}
		if got, err := newMachine(p).run("main"); err != nil || got != 63 {
			t.Fatalf("got %d, %v, want 63", got, err)
		}
	}
}
