package ir

import (
	"strings"
	"testing"
)

func TestBorrowedArrays(t *testing.T) {
	p, err := ParseUnits(pair(`
   unsigned char result;
   void fill(unsigned char *p);
   unsigned char read(const unsigned char *p);
   static const unsigned char weights[5] = { [3] = 9 };
   void main(){
      unsigned char buf[5];
      fill(buf);
      result=buf[2]+read(&weights[1]);
   }
 `, `
   void put(unsigned char *s){++s;*s=7;}
   void fill(unsigned char out[]){put(out+1);}
   unsigned char read(const unsigned char *p){return p[2];}
 `))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	if _, err = m.run("main"); err != nil || m.mem["result"] != 16 {
		t.Fatal(err, m.mem)
	}
	for k := range p.Funcs {
		f := &p.Funcs[k]
		if f.Name != "main" {
			continue
		}
		for j := range f.Code {
			if f.Code[j].Name == "fill" {
				f.Code[j].Bases[0] = ""
			}
		}
	}
	if p.Verify() == nil {
		t.Fatal("missing caller array accepted")
	}
}

func TestPointerDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, diag string }{
		{"static const char a[2]={1}; void f(char *p){} void main(){f(a);}", "discards const"},
		{"void f(const char *p){p[0]=3;} void main(){}", "pointer to const"},
		{"void f(char *p){char b=p;} void main(){}", "pointer escape"},
		{"void f(char *p);void f(char c){} void main(){}", "conflicting"},
		{"void f(char *p);void f(const char *p){} void main(){}", "conflicting"},
		{"char a[2];void f(char *p){p[0]=3;}void irq(){f(a);}void main(){a[0]=1;}", "volatile"},
	} {
		var bindings map[int]string
		if tc.diag == "volatile" {
			bindings = map[int]string{1: "irq"}
		}
		_, err := ParseUnitsWithInterrupts([]Unit{{Source: []byte(tc.src)}}, bindings)
		if err == nil || !strings.Contains(err.Error(), tc.diag) {
			t.Errorf("%s: %v", tc.src, err)
		}
	}
}

func TestPointerOffsets(t *testing.T) {
	p := mustParseIR(t, `
 unsigned char a[8]={1,2,3,4,5,6,7,8};
 unsigned int result;
 void consume(const unsigned char *p){
    result=*p++;
    result+=*p;
    p-=2;
    result+=p[0];
 }
 void main(){consume(&a[3]-1+2);}
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 5+6+4 {
		t.Fatal(err, m.mem)
	}
}

func TestSpecializedPointerCalls(t *testing.T) {
	p, err := ParseUnits(pair(`
 unsigned char result;
 unsigned char relay(const unsigned char *);
 unsigned char buf[2]={1,2};
 unsigned char arg(unsigned char x){return relay(&x);}
 void main(){
  unsigned char local=3;
  result=relay((buf))+relay((buf)+1)+relay((&local))+relay(("A"))+arg(4)+relay("A");
 }`, `
 unsigned char read(const unsigned char *p){return *p;}
 unsigned char relay(const unsigned char *p){
  static unsigned char count;
  unsigned char copy[1];
  copy[0]=read(p);
  ++count;
  return read(copy)+count;
 }`))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 161 {
		t.Fatal(err, m.mem)
	}
	// Two offsets into buf share a specialization. Other bases have
	// independent frames while the block static tracks all six calls.
	n := 0
	for _, f := range p.Funcs {
		if f.Name == "relay" || strings.HasPrefix(f.Name, "relay.base") {
			n++
		}
	}
	if n != 4 {
		t.Fatalf("got %d relay variants, want 4", n)
	}
}

func TestScalarPointerArguments(t *testing.T) {
	p := mustParseIR(t, `
 int out=3, result;
 void inc(int *p){++*p;}
 int change(int n){inc(&n);return n;}
 void main(){
   int local=7;
   inc(&out);
   inc(&local);
   out+=change(local); result=out;
 }`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 13 {
		t.Fatal(err, m.mem)
	}
}

func TestMixedPointerDiagnostics(t *testing.T) {
	for _, src := range []string{
		`void f(int *p){} void main(){f("x");}`,
		`void f(int *p){} void main(){const int x=1; f(&x);}`,
		`void f(char *p){} void main(){volatile char x;f(&x);}`,
		`void f(int *p){} void main(){char x;f(&x);}`,
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}
