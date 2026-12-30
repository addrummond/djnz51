package parse

import (
	"errors"
	"fmt"
	"slices"
	"testing"
)

// A consumer that inventories direct calls without a target type system.
func ExampleInspect() {
	u, err := Parse(`
 int read(void);
 int scale(int);
 int sample(void) { return scale(read()); }
 `, "sample.c")
	if err != nil {
		panic(err)
	}
	for _, decl := range u.Declarations {
		if decl.Body == nil {
			continue
		}
		caller := decl.Declarators[0].Name.Text
		Inspect(decl.Body, func(n Node) bool {
			if call, ok := n.(*Expr); ok && call.Kind == ExprCall && call.Left.Kind == ExprName {
				fmt.Println(caller, "calls", call.Left.At.Text)
			}
			return true
		})
	}
	// Output:
	// sample calls scale
	// sample calls read
}

func TestInspectNestedSyntax(t *testing.T) {
	u := unit(t, `
 typedef int T;
 struct S { int a : width(); };
 int f(int a[bound()]) {
 int x[] = {[index()] = value()};
 for(int i=start();test(i);step()) {
 if(i) continue;
 use((T){source()});
 }
 do draw(); while(again());
 return _Generic(select(), T: yes(), default: no());
 }`)
	var calls []string
	Inspect(u, func(n Node) bool {
		if x, ok := n.(*Expr); ok && x.Kind == ExprCall {
			calls = append(calls, x.Left.At.Text)
			return x.Left.At.Text != "use"
		}
		return true
	})
	want := []string{"width", "bound", "index", "value", "start", "test", "step", "use", "draw", "again", "select", "yes", "no"}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls %v", calls)
	}
}

func TestDiagnostics(t *testing.T) {
	const src = "int a = ;\nint f(){int b = ; return 3;}\nint c;"
	partial, err := Parse(src, "p.c")
	var d Diagnostic
	if partial != nil || !errors.As(err, &d) || d.At.Line != 1 || d.At.Col != 9 {
		t.Fatal(err)
	}
	u, ds := Options{}.ParseUnit(src, "p.c")
	if len(ds) != 2 || ds[0].At.Line != 1 || ds[1].At.Line != 2 || len(u.Declarations) != 3 || u.Declarations[2].Declarators[0].Name.Text != "c" {
		t.Fatal(ds)
	}
}
