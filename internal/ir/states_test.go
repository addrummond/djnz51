package ir

import (
	"slices"
	"testing"
)

func TestStateEncodingBoundaries(t *testing.T) {
	for _, tc := range []struct {
		decl, body string
		compact    bool
	}{
		{"int state=-300;", "if(state==-300)state=556;else state=-300;", true},
		{"int state;", "state=input; if(state==300)state=556;", false},
		{"volatile int state;", "if(state==300)state=556;", false},
		{"int state;", "if(state==300)state=556; out=state+1;", false},
		{"int state;", "if(state==300)state=556; out=state<400;", false},
		{"int state; int *volatile ptr=&state;", "if(state==300)state=556; out=*ptr;", false},
		{"int state;", "int copy=state; if(copy==300)state=556; out=copy;", false},
	} {
		p, err := Parse([]byte(tc.decl + " volatile int input,out; void main(void){while(input){" + tc.body + "}}"))
		if err != nil {
			t.Fatal(err)
		}
		q, err := p.OptimizeDispatch()
		if err != nil {
			t.Fatal(err)
		}
		values := q.StateValues["state"]
		if (values != nil) != tc.compact {
			t.Fatalf("%s: %v", tc.body, q.StateValues)
		}
		if tc.compact && (!slices.Equal(values, []int{0, 556, -300}) || !slices.Equal(q.Initial["state"], []byte{2}) || len(p.Initial["state"]) != 2) {
			t.Fatal(values, q.Initial, p.Initial)
		}
	}
}

func TestStateCodeCapacity(t *testing.T) {
	s := &stateSlot{typ: Uint, tested: true, written: true}
	slots := map[string]*stateSlot{"state": s}
	for i := range 255 {
		s.values = append(s.values, 300+uint64(i))
	}
	if len(stateCodes(slots)["state"]) != 256 {
		t.Fatal("expected a full byte of codes")
	}
	s.values = append(s.values, 555)
	if len(stateCodes(slots)) != 0 {
		t.Fatal("257 states cannot fit a byte")
	}
}

// The first visit to again sees flag==1. The next iteration must
// invalidate any shortcut based on the first visit alone.
func TestPredicateShortcutLoop(t *testing.T) {
	const src = `volatile unsigned char input,result;
 void main(void){
  unsigned char flag=1, n=input;
  result=0;
  do {
    if(input)goto again;
    flag=0;
    again: if(flag==0)result+=3;else result+=7;
    flag^=1;
  }while(n--);
 }`
	p := mustParseIR(t, src)
	q, err := p.PropagateBits()
	if err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		m := newMachine(q)
		m.mem["input"] = uint64(i)
		if _, err := m.run("main"); err != nil {
			t.Fatal(err)
		}
		want := uint64(3 * (i + 1))
		if i > 0 {
			want += 4 * uint64((i+2)/2)
		}
		if got := m.mem["result"]; got != want {
			t.Fatalf("%d: %d want %d", i, got, want)
		}
	}
}
