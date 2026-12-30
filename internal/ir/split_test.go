package ir

import (
	"reflect"
	"testing"
)

func TestSplitCallsKeepsRuntimeFallback(t *testing.T) {
	p, err := Parse([]byte(`
 volatile unsigned char input,output;
 unsigned char scale(unsigned char x,unsigned char n){return x/n;}
 void main(void){
  output=scale(input,3);
  output=scale(input,input);
  output=scale(input,3);
  output=scale(input,5);
 }`))
	if err != nil {
		t.Fatal(err)
	}
	calls := func(p *Program) []string {
		var names []string
		for _, f := range p.Funcs {
			if f.Name == "main" {
				for _, i := range f.Code {
					if i.Op == OpCall {
						names = append(names, i.Name)
					}
				}
			}
		}
		return names
	}
	count := 0
	p.SplitCalls(func(q *Program) {
		count++
		want := []string{"scale.const1", "scale", "scale.const1", "scale.const2"}
		if got := calls(q); !reflect.DeepEqual(got, want) {
			t.Fatal(got)
		}
		for _, f := range q.Funcs {
			switch f.Name {
			case "scale":
				if len(f.Params) != 2 {
					t.Fatal(f.Params)
				}
			case "scale.const1", "scale.const2":
				if len(f.Params) != 1 || !f.Arguments[1].Constant {
					t.Fatal(f.Arguments)
				}
			}
		}
	})
	if count != 1 || !reflect.DeepEqual(calls(p), []string{"scale", "scale", "scale", "scale"}) {
		t.Fatal(count, calls(p))
	}
}
