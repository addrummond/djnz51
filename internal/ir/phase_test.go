package ir

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkFrontendStrings(b *testing.B) {
	for _, size := range []int{16, 128, 1024} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			src := []byte("const char rows[][64]={" + strings.Repeat("\""+strings.Repeat("x", size/min(16, (size+63)/64))+"\",", (size+63)/64) + "}; void main(void){}")
			for b.Loop() {
				if _, err := Parse(src); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestStringExtent(t *testing.T) {
	for _, tc := range []struct {
		init string
		size int
	}{{`""`, 3}, {`"abc",""`, 6}, {`[3]=""`, 12}, {`"abc","\0"`, 6}} {
		mustParseIR(t, fmt.Sprintf("const char a[][3]={%s};static_assert(sizeof a==%d);void main(void){}", tc.init, tc.size))
	}
	p := mustParseIR(t, `const signed char hi[]="\xff"; [[djnz51::data]] char a[2][4]={"xx",[0]="a" "\0b",[1]=""};volatile char out; void main(void){out=hi[0]+a[0][0];}`)
	if string(p.Tables[0].Data) != "\xff\x00" || string(p.Initial["a"]) != "a\x00b\x00\x00\x00\x00\x00" {
		t.Fatal(p.Tables, p.Initial)
	}
	for _, src := range []string{`const signed char x[][2]={"\xff"};`, `const signed char x[]={128};`} {
		if _, err := Parse([]byte(src + "void main(void){}")); err == nil {
			t.Fatal(src)
		}
	}
}

func TestSpecifierConflicts(t *testing.T) {
	for _, d := range []string{"_Atomic(int) int a;", "int _Atomic(int) a;", "_Atomic(int) _Atomic(char) a;", "typedef int T; T float a;", "typeof(int) typeof(char) a;", "int typeof(int) a;", "typeof(int) int a;", "struct A struct B a;"} {
		if _, err := Parse([]byte(d + "void main(void){}")); err == nil || !strings.Contains(err.Error(), "conflicting type specifiers") {
			t.Errorf("%s: %v", d, err)
		}
	}
	mustParseIR(t, "typedef int T; const _Atomic(int) a; long unsigned int b; void main(void){T T=1;}")
}

func TestCheckedStringWrites(t *testing.T) {
	const src = `void main(void){
 char a[6]={"ab" "\0c",[1]=0};
 char b[2][3]={"bad",[0]="y",[1]="abc"};
 }`
	u := readUnit(Unit{Name: "strings.c", Source: []byte(src)}, false, 0)
	m, err := checkUnits([]syntaxUnit{u}, nil, MemoryModel{}, &addressPlan{})
	if err != nil {
		t.Fatal(err)
	}
	items := m.functions[0].body.items
	writes := items[0].action.locals[0].writes
	if len(writes) != 6 {
		t.Fatalf("writes %v", writes)
	}
	byIndex := map[int]initWrite{}
	for _, w := range writes {
		byIndex[w.index] = w
		if (w.kind == sourceValue) != (w.checked != nil) {
			t.Fatalf("unexpected expression payload %+v", w)
		}
	}
	if byIndex[0].raw != 'a' || byIndex[0].at.Text != `"ab"` || byIndex[2].at.Text != `"\0c"` || byIndex[1].kind != sourceValue || byIndex[1].checked.bits != 0 || byIndex[2].kind != knownUnit || byIndex[2].terminator || byIndex[3].raw != 'c' || !byIndex[4].terminator || byIndex[5].kind != omittedZero {
		t.Fatalf("lost provenance or explicit zeros: %+v", writes)
	}
	writes = items[1].action.locals[0].writes
	var data [6]byte
	for _, w := range writes {
		data[w.index] = byte(w.raw)
	}
	if len(writes) != len(data) || string(data[:]) != "y\x00\x00abc" {
		t.Fatalf("replacement writes %+v", writes)
	}
}

func TestPhaseDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, msg string }{
		{`void f(){for(static int i=0;;)break;}`, "1:14: static declaration in for initializer"},
		{`void f(){for(int static i=0;;)break;}`, "1:18: static declaration in for initializer"},
		{`void f(){for(int [[djnz51::data]] i=0;;)break;}`, "RAM placement"},
		{`void f(){for(int i [[djnz51::xdata]]=0;;)break;}`, "RAM placement"},
		{`void f(){for(int * [[djnz51::idata]] p=0;;)break;}`, "RAM placement"},
		{"const signed char t[][3]={\"a\"\n \"\\xff\"};", "2:2: expected signed byte"},
		{"void f(){char a[2]=\n \"abc\";}", "2:2: string too long"},
		{`void f(){switch(1){case -1:break;case -1:break;}}`, "duplicate case"},
		{`void f(){goto missing;}`, "undefined label"},
		{`void f(){_Atomic(int) v;__djnz51_atomic_load_explicit(&v,3);}`, "invalid memory order"},
	} {
		u := readUnit(Unit{Name: "bad.c", Source: []byte(tc.src)}, false, 0)
		plan := &addressPlan{full: map[string]bool{}}
		for range 2 {
			m, err := checkUnits([]syntaxUnit{u}, nil, MemoryModel{}, plan)
			if m != nil || err == nil || !strings.Contains(err.Error(), tc.msg) || plan.changed {
				t.Errorf("%s: %v", tc.src, err)
			}
		}
	}
}

func TestProvenanceIncludesPunctuation(t *testing.T) {
	p := mustParseIR(t, `#line 1 "base.c"
 void main(){
#line 42 "first.h"
 ;
#line 42 "second.h"
 ;
#line 90 "third.h"
 ;
#line 4 "base.c"
 }`)
	f := p.Funcs[0]
	if f.SourceFile(42) != "" || f.SourceFile(90) != "third.h" || f.SourceFile(4) != "base.c" {
		t.Fatal(f.lineFiles)
	}
}

func TestCheckedTagScope(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 struct S{int a;};
 typedef struct S Outer;
 int v;
 void main(void){
 struct S{char b;};struct S x={3};
 {struct S{int c;}; struct S y={4};v=y.c;}
 Outer z={5};
 v+=x.b+z.a;
 }
 `))
	if _, err := m.run("main"); err != nil || m.mem["v"] != 12 {
		t.Fatal(err, m.mem)
	}
}
