package ir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
)

func TestTargetHeadersAndEnums(t *testing.T) {
	const src = `
#include <stdint.h>
#include <limits.h>
#include <stddef.h>
#include <stdbool.h>
#include <stdint.h>

typedef enum { NO_PRESS, SHORT_PRESS, LONG_PRESS } button_press_t;
enum Limits { NEGATIVE=-3, SECOND, LENGTH=1 << LONG_PRESS, LAST=LENGTH-1, };
static_assert((SECOND==-2 && LENGTH==4), "enum constants");
static_assert(sizeof(uint16_t) * CHAR_BIT == UINT16_WIDTH, "target width");
_Static_assert(UINT32_MAX+1UL==0, "unsigned wrap");
static_assert(INT16_MIN < 0 && INT16_MAX == 32767);
static_assert((uint32_t)-1==UINT32_MAX);
static_assert((uint8_t)511==255);
static_assert(sizeof(size_t)==2 && sizeof(bool)==1);
static_assert(1 || 1/0);
static_assert(9/2 == 4 && -9%2 == -1);
static const uint8_t glyphs[LENGTH] = {'0', '\x47', '\0', '\''};
static_assert(sizeof glyphs == LENGTH);
button_press_t press;
volatile uint8_t raw;
uint8_t result;
void main(){
    size_t n=sizeof(raw);
    static_assert(sizeof press==1 && sizeof LONG_PRESS==2 && sizeof(press+1)==2);
    press=LONG_PRESS;
    result=(uint8_t)(glyphs[LAST] + press + n);
}
`
	path := filepath.Join(t.TempDir(), "headers.c")
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	preprocessed, err := cpp.Process(path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := mustParseIR(t, string(preprocessed))
	m := newMachine(p)
	if _, err = m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 42 || len(m.trace) != 0 {
		t.Fatalf("memory %v accesses %v", m.mem, m.trace)
	}
}

func TestTypeShadowing(t *testing.T) {
	p := mustParseIR(t, `
 typedef unsigned char T;
 typedef T Byte;
 typedef bool Flag;
 unsigned int result;
 enum E{ Value=3 };
 void main(){
    T b=250;
    {int T=Value; result=T;}
    {typedef unsigned long T; T w=65536UL;
        Flag f=w;
        enum E { Value=7 };
        result+=sizeof(T)+f+Value;
    }
    result+=sizeof(T)+b+(Byte)260+Value;
 }
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 273 {
		t.Fatal(m.mem)
	}
}

func TestTypeUnits(t *testing.T) {
	p, err := ParseUnits(pair(`
 typedef unsigned char Value;
 enum {LIMIT=3};
 Value read(Value);
 Value result;
 void main(){result=read(LIMIT);}
 `, `
 typedef unsigned int Value;
 enum {LIMIT=6};
 unsigned char read(unsigned char x){
   static_assert(sizeof(Value)==2);
   return x+LIMIT;
 }
 `))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	if _, err = m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 9 {
		t.Fatal(m.mem)
	}
	if _, err = ParseUnits(pair("typedef unsigned int T; T data; void main(){}", "typedef unsigned char T; extern T data;")); err == nil || !strings.Contains(err.Error(), "conflicting declaration") {
		t.Fatal(err)
	}
}

func TestUnevaluatedOperands(t *testing.T) {
	p := mustParseIR(t, `
 unsigned int missing();
 volatile unsigned char v;
 unsigned int result;
 void main(){
    char a[2+3];
    result=sizeof(missing())+sizeof(v+1)+sizeof((a))+sizeof(a[v])+sizeof(v++)+sizeof(v / 0);
 }
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 13 || len(m.trace) != 0 {
		t.Fatalf("memory %v accesses %v", m.mem, m.trace)
	}
}

func TestPointerSizes(t *testing.T) {
	p := mustParseIR(t, `
 struct Record { unsigned long value; };
 static_assert(sizeof(void *)==2 && sizeof(const unsigned char *restrict)==2);
 static_assert(sizeof(struct Record *const)==2 && sizeof(__int24 *)==2);
 char value;
 static char *alias=&value;
 unsigned char *stored;
 static_assert(sizeof(alias)==2 && sizeof stored==2);
 unsigned int result;
 unsigned int sizes(const char *p, unsigned long words[], struct Record *r) {
     static_assert(sizeof((p))==2 && sizeof(words)==2 && sizeof r==2);
     return sizeof(*p)+sizeof(*words)+sizeof(r);
 }
 struct Record record;
 unsigned long data[3];
 void main() {
     unsigned char *local;
     static_assert(sizeof(local)==2 && sizeof(*local)==1);
     result=sizes(&value,data,&record)+sizeof(local)+sizeof(data);
 }
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 21 {
		t.Fatal(m.mem, err)
	}
}

func TestTypeDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"typedef char A; int A;", "conflicting"},
		{"typedef char A; typedef int A;", "conflicting"},
		{"enum {N}; typedef int N;", "conflicting"},
		{"enum E : int {N=32767,M};", "outside underlying type"},
		{"enum E {A}; enum E {B};", "duplicate tag"},
		{"enum Absent v;", "unknown enum"},
		{"enum {X=1/0};", "division by zero"},
		{"enum {X=32767 + 1};", "signed overflow"},
		{"enum {X=1U<<16};", "invalid shift"},
		{"unsigned x; static_assert(x);", "constant expression"},
		{"int x; static_assert(x++);", "constant expression"},
		{"int x; enum {N=x++};", "constant expression"},
		{"int x; int y=x++;", "constant expression"},
		{"int x; unsigned char y[x++];", "constant expression"},
		{"int **p; int *q=&p;", "expected address"},
		{"static_assert(0, \"wrong target\");", "wrong target"},
		{"static_assert(sizeof(void));", "sizeof void"},
		{"int x='\\x100';", "character constant"},
		{"typedef int N; void f(){N=3;}", "identifier"},
		{"void f(){typedef const char T; T x=1; x=0;}", "const local"},
	} {
		_, err := Parse([]byte(tc.src + "void main(){}"))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v want %s", tc.src, err, tc.want)
		}
	}
}

func FuzzConstantExpression(f *testing.F) {
	for _, s := range []string{"sizeof(unsigned long)", "((unsigned char)255+1)", "0 && 1 / 0", "1U << 14", "'a'", "(unsigned long)-1", "sizeof(n)", "sizeof(n++)", "n++", "sizeof(int*)"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = Parse([]byte("int n;static_assert(" + s + ");void main(){}"))
	})
}

func TestEnumStorageAndPromotion(t *testing.T) {
	p := mustParseIR(t, `
	enum Mode { MAXIMUM=255 };
	enum Sign { LOW=-128, HIGH=127 };
	enum Mixed { MINUS=-1, PLUS=128 };
	enum Wide { BIG=256 };
	enum Negative { SMALL=-129 };
	enum Mode modes[3];
	struct Pair {enum Sign x; enum Mode y;};
	static_assert(sizeof(modes)==3 && sizeof(struct Pair)==2);
	static_assert(sizeof(enum Mixed)==2 && sizeof(enum Wide)==2 && sizeof(enum Negative)==2);
	static_assert(sizeof(MAXIMUM)==2 && sizeof(LOW)==2);
	volatile enum Sign s;
	volatile enum Mode u;
	int out;
	void main(void){
		{ enum Mode { OTHER=300 }; static_assert(sizeof(enum Mode)==2); }
		static_assert(sizeof(enum Mode)==1);
		s=LOW; u=MAXIMUM; out=s+u;
	}`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["out"] != 127 {
		t.Fatalf("enum arithmetic: %v %v", m.mem, err)
	}
}
