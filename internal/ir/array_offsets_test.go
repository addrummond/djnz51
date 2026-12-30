package ir

import (
	"slices"
	"testing"
)

func TestFullWidthArrayAccess(t *testing.T) {
	p := mustParseIR(t, `
 volatile unsigned char index;
 volatile unsigned int cell[1];
 const unsigned int table[1]={17};
 unsigned int result;
 void main(void) {
   cell[index] = 5;
   ++cell[index];
   result=*(cell+index)+index[table];
 }`)
	q, err := p.PropagateBits()
	if err != nil {
		t.Fatal(err)
	}
	if q == p {
		t.Fatal("missing offset rewrite")
	}
	var loads, stores, lookups int
	for _, f := range q.Funcs {
		zero := make([]bool, len(f.Temps))
		for _, i := range f.Code {
			id := i.X
			switch i.Op {
			case OpConst:
				zero[i.Dst] = i.Value == 0
				continue
			case OpALoad:
				loads++
			case OpAStore:
				stores++
				id = i.Y
			case OpLookup:
				lookups++
			default:
				continue
			}
			if !zero[id] {
				t.Errorf("dynamic offset for %s", i.Name)
			}
		}
	}
	if loads != 2 || stores != 2 || lookups != 1 {
		t.Fatalf("got %d loads, %d stores, %d lookups", loads, stores, lookups)
	}
	want := []access{{"index", false, 0}, {"cell[0]", true, 5}, {"index", false, 0}, {"cell[0]", false, 5}, {"cell[0]", true, 6}, {"index", false, 0}, {"cell[0]", false, 6}, {"index", false, 0}}
	for _, program := range []*Program{p, q} {
		m := newMachine(program)
		if _, err := m.run("main"); err != nil || m.mem["result"] != 23 || !slices.Equal(m.trace, want) {
			t.Fatal(err, m.trace, m.mem)
		}
	}
}

func TestArrayOffsetBoundaries(t *testing.T) {
	p := mustParseIR(t, `
 volatile unsigned char index;
 unsigned char a[1], b[2], count, result;
 unsigned char next(void){++count;return index;}
 unsigned char get(unsigned char p[1], unsigned char i){return p[i];}
 void main(void){
  a[next()]=7; b[1]=32;
  result=get(a,index)+get(b,index+1);
  result+= &a[index+1] - a;
 }`)
	q, err := p.PropagateBits()
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(q)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 40 || m.mem["count"] != 1 {
		t.Fatal(err, m.mem)
	}
}

func TestSingleRecordOnePast(t *testing.T) {
	p := mustParseIR(t, `
 struct S {unsigned char x; unsigned int y;} a[1];
 volatile unsigned char i;
 int first,last;
 void main(void){
  first=&a[i++]-a;
  last=&a[i]-a;
  last+=&a[1]-a;
 }`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["first"] != 0 || m.mem["last"] != 2 || m.mem["i"] != 1 {
		t.Fatal(err, m.mem)
	}
}
