package ir

import (
	"reflect"
	"testing"
)

func TestForwardScalars(t *testing.T) {
	const src = `
 volatile unsigned char input, result;
 unsigned char sample(void){return input++;}
 void main(void){
  unsigned char changed=sample(),copy=changed;
  if(copy) result=copy;
 }`
	p := mustParseIR(t, src)
	old := mustParseIR(t, src)
	q, pcs := p.ForwardScalars(nil)
	if err := q.Verify(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p, old) {
		t.Fatal("mutated original graph")
	}
	for _, f := range q.Funcs {
		if f.Name != "main" {
			continue
		}
		calls := 0
		for _, i := range f.Code {
			if i.Op == OpCall {
				calls++
			}
		}
		if calls != 1 || len(f.Locals) != 1 || len(pcs) == 0 {
			t.Fatalf("calls=%d locals=%v mapping=%v", calls, f.Locals, pcs)
		}
	}
}

func TestForwardScalarBarriers(t *testing.T) {
	for _, body := range []string{
		"volatile unsigned char a=input; result=a;",
		"unsigned char a=input; if(input) a=4; result=a;",
		"unsigned char a=input; use(&a); result=a;",
	} {
		p := mustParseIR(t, "volatile unsigned char input,result; void use(unsigned char *p){*p=5;} void main(void){"+body+"}")
		if _, mapping := p.ForwardScalars(nil); mapping != nil {
			t.Fatal(body)
		}
	}
}
