package ir

import (
	"reflect"
	"sync"
	"testing"
)

func TestSplitTrialsIndependent(t *testing.T) {
	p, err := Parse([]byte(`
 volatile unsigned char input,output;
 unsigned char scale(unsigned char x,unsigned char n){return x/n;}
 void main(void){
  output=scale(4,input);
  output=scale(input,2);
  output=scale(input,input);
 }`))
	if err != nil {
		t.Fatal(err)
	}
	var trials []func() *Program
	p.SplitTrials(func(build func() *Program) { trials = append(trials, build) })
	if len(trials) != 2 {
		t.Fatal(len(trials))
	}
	var wg sync.WaitGroup
	for slot, build := range trials {
		wg.Go(func() {
			q := build()
			if q == nil {
				t.Errorf("invalid trial for argument %d", slot)
				return
			}
			for _, f := range q.Funcs {
				if f.Name == "scale.const1" {
					if !f.Arguments[slot].Constant || f.Arguments[1-slot].Constant {
						t.Errorf("argument %d: %v", slot, f.Arguments)
					}
					return
				}
			}
			t.Errorf("missing specialization for argument %d", slot)
		})
	}
	wg.Wait()
}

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
