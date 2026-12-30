package ir

import "testing"

func TestShortCircuitEffects(t *testing.T) {
	p := mustParseIR(t, `
 unsigned char hits;
 unsigned char result;
 unsigned char probe(unsigned char v){++hits;return v;}
 void main(){
   if (false && probe(1) || probe(1) && (probe(0) || probe(1))) ++result;
   if (!(true || probe(0))) result=99;
   if ((result + 1) == 2 && !probe(0)) ++result;
   for (unsigned char i=0; i<3 && probe(1);i++) ++result;
   do { --result; } while (result>2 && (false || probe(1)));
   while (probe(0) && probe(1)) ++result;
 }
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["hits"] != 10 || m.mem["result"] != 2 {
		t.Fatal(m.mem)
	}
}

func TestShortCircuitReachability(t *testing.T) {
	p := mustParseIR(t, `
 unsigned char missing();
 void main(){
    if(false && missing())main();
    if(true || missing())return;
    main();
 }
 `)
	if len(p.Funcs) != 1 || len(p.Funcs[0].Code) == 0 {
		t.Fatal(p.Funcs)
	}
}
