package ir

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"testing"

	"github.com/addrummond/djnz51/internal/parse"
)

// Zero the lexer's input to expose any dependence on original punctuation
// or shared slices during binding, checking and lowering.
func TestDetachedUnit(t *testing.T) {
	const source = `
 typedef unsigned char Byte;
 struct S { Byte a; int b; };
 enum E { N=2, M=N+1 };
 _Static_assert(sizeof(struct S)==3);
 volatile Byte out;
 int a[M]={ [2]=4 };
 int *p=&a[N];
 typedef unsigned __djnz51_va_list;
 extern const Byte glyphs[];
 struct S state;
 void update(struct S *s, const char *label) {s->a=label[0];}
 int first(int n, ...){
   __djnz51_va_list ap,copy;
   __djnz51_va_start(ap,n);
   __djnz51_va_copy(copy,ap);
   int v=__djnz51_va_arg(copy,int);
   __djnz51_va_end(copy);
   __djnz51_va_end(ap);
   return v;
 }
 int inc(int x){return x+1;}
 int compute(int n) {
   extern volatile Byte out;
   static int count=0;
   typedef int Row[n];
   _Static_assert(sizeof(int)==2);
   int values[n];
   update(&state,"A" "B");
   count=first(1,glyphs[0]);
   int (*fn)(int)=inc;
   int total=0;
   for(int i=0;i<n;i++){
      values[i]=fn(i);
      total+=values[i];
   }
   return _Generic(total,int: total, default: 0) + count + state.a;
 }
 void main(void){out=(Byte)compute(3);}
 `
	ts := parse.Lex(source, "unit.c", func(at token, msg string) { t.Fatalf("%v: %s", at, msg) })
	r := parse.Parser{Tokens: ts}
	u := r.Unit()
	if r.Message != "" {
		t.Fatal(r.Message)
	}
	clear(ts)
	glyphs, err := parse.Parse("const unsigned char glyphs[]={7};", "data.c")
	if err != nil {
		t.Fatal(err)
	}
	trees := []syntaxUnit{{name: "unit.c", tree: u}, {name: "data.c", tree: glyphs}}
	snapshot := func() []byte {
		data, err := json.Marshal([]*parse.Unit{u, glyphs})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	before := snapshot()
	for _, far := range []bool{false, true, false} {
		if _, err := compileTrees(trees, nil, false, MemoryModel{FarPointers: far}); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(snapshot(), before) {
			t.Fatal("compilation changed syntax")
		}
	}
	plan := &addressPlan{full: map[string]bool{}}
	var checked *checkedModule
	for {
		plan.current = maps.Clone(plan.full)
		plan.changed = false
		checked, err = checkUnits(trees, nil, MemoryModel{}, plan)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(snapshot(), before) {
			t.Fatal("checking changed syntax")
		}
		// Stabilize specialization before destroying the source of the final pass.
		if _, err = checked.build(plan, false, len(trees)); err != nil {
			t.Fatal(err)
		}
		if !plan.changed {
			break
		}
	}
	checked, err = checkUnits(trees, nil, MemoryModel{}, plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, tree := range trees {
		var nodes []parse.Node
		parse.Inspect(tree.tree, func(n parse.Node) bool { nodes = append(nodes, n); return true })
		for _, n := range nodes {
			reflect.ValueOf(n).Elem().SetZero()
		}
	}
	clear(trees)
	prog, err := checked.build(plan, false, len(trees))
	if err != nil || prog == nil {
		t.Fatalf("detached build: %v", err)
	}
	m := newMachine(prog)
	if _, err := m.run("main"); err != nil || m.mem["out"] != 6+7+'A' {
		t.Fatal(err, m.mem)
	}
	if len(prog.Addresses) != 1 || prog.Addresses[0].Addend != 4 {
		t.Fatal("missing relocation")
	}
}
