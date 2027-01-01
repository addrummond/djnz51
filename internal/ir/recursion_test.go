package ir

import (
	"errors"
	"strings"
	"testing"
)

func TestDirectRecursion(t *testing.T) {
	const src = `
 unsigned int gcd(unsigned int a,unsigned int b){
  if (!b) return a;
  return gcd(b,a%b);
 }
 void rotate(unsigned char n,unsigned char a,unsigned char b);
 unsigned char result;
 void rotate(unsigned char n,unsigned char a,unsigned char b){
  if (!n){result=a;return;}
  rotate(n-1,b,a);
 }
 [[djnz51::max_depth(8)]] unsigned int fact(unsigned int n){
  if(n<=1)return 1;
  return n*fact(n-1);
 }
 [[djnz51::max_depth(10)]] unsigned int fib(unsigned int n){
  if(n<2)return n;
  return fib(n-1)+fib(n-2);
 }
 [[djnz51::max_depth(6)]] unsigned int saved(unsigned int n){
  unsigned int x=n*3;
  if(n==0)return 7;
  return saved(n-1)+x;
 }
 void main(){gcd(15,5);rotate(2,3,4);fact(5);fib(6);saved(4);}
 `
	p := mustParseIR(t, src)
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			if i.Op == OpCall && i.Name == f.Name {
				t.Fatal("self edge", f.Name)
			}
		}
		if (f.Name == "rotate" || f.Name == "gcd") && len(f.Objects) > 0 {
			t.Fatal(f.Objects)
		}
	}
	for _, tc := range []struct {
		name string
		args []uint64
		want uint64
	}{
		{"gcd", []uint64{1071, 462}, 21},
		{"fact", []uint64{8}, 40320},
		{"fib", []uint64{10}, 55},
		{"saved", []uint64{5}, 52},
	} {
		m := newMachine(p)
		m.budget = 1000000
		got, err := m.run(tc.name, tc.args...)
		if err != nil || got != tc.want {
			t.Errorf("%s got %d, %v want %d", tc.name, got, err, tc.want)
		}
	}
	m := newMachine(p)
	if _, err := m.run("rotate", 201, 3, 4); err != nil || m.mem["result"] != 4 {
		t.Fatal(err, m.mem)
	}
	m.budget = 10000
	if _, err := m.run("fact", 9); !errors.Is(err, timeout) {
		t.Fatal("missing depth trap", err)
	}
}

func TestRecursionBoundaries(t *testing.T) {
	p := mustParseIR(t, `
 _Bool odd(unsigned char n){
   if (n<2) return n;
   return odd(n-2);
 }
 [[djnz51::max_depth(1)]] unsigned int one(unsigned int n){
   if (!n) return 17;
   return one(n-1)+1;
 }
 void main(){odd(255);one(0);}`)
	m := newMachine(p)
	for _, n := range []uint64{0, 1, 254, 255} {
		m.budget = 10000
		if got, err := m.run("odd", n); err != nil || got != n%2 {
			t.Fatalf("odd(%d) = %d, %v", n, got, err)
		}
	}
	if got, err := m.run("one", 0); err != nil || got != 17 {
		t.Fatal(got, err)
	}
	if _, err := m.run("one", 1); !errors.Is(err, timeout) {
		t.Fatal("missing trap", err)
	}
}

func TestRecursionDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"[[djnz51::max_depth(0)]] void f(){} void main(){}", "max_depth"},
		{"[[djnz51::max_depth(257)]] void f(){} void main(){}", "max_depth"},
		{"[[djnz51::max_depth(4)]] void f(); void main(){}", "function definition"},
		{"[[djnz51::max_depth(160)]] int f(int x){if(x)return f(x-1)+x;return 0;} void main(){f(2);}", "save array"},
	} {
		if _, err := Parse([]byte(tc.src)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.src, err)
		}
	}
}

func TestResolvedCycles(t *testing.T) {
	for _, src := range []string{
		`void (*hook)(void);void recur(){hook=recur;hook();}void main(){recur();}`,
		`void a(){} void (*x)(void);int n;void recurse(){x();}void main(){x=n?a:recurse;x();}`,
		`void (*hook)(void); [[djnz51::max_depth(4)]] void f(void){hook=f;hook();} void main(){f();}`,
		`void g(void); [[djnz51::max_depth(4)]] void f(void){g();} void g(void){f();} void main(){f();}`,
		`[[djnz51::max_depth(3)]] int f(int x){int *p=&x; if(x)return f(x-1)+*p;return 0;} void main(){f(2);}`,
	} {
		p := mustParseIR(t, src)
		if err := p.Verify(); err != nil {
			t.Fatal(err)
		}
		for _, f := range p.Funcs {
			for _, i := range f.Code {
				if i.Op == OpCall && i.Name == f.Name {
					t.Fatal("unexpected self call", f.Name)
				}
			}
		}
	}
}

func TestTailReturnForwarding(t *testing.T) {
	p := mustParseIR(t, `
 volatile unsigned observed;
 [[djnz51::max_depth(1)]] unsigned loop(unsigned n){
   return n ? loop(n-1) : 513;
 }
 unsigned narrow(unsigned n){
   if(!n)return 513;
   unsigned char x=narrow(n-1);
   return x;
 }
 unsigned publish(unsigned n){
   if(!n)return 513;
   observed=publish(n-1);
   return observed;
 }
 void main(){loop(8);narrow(1);publish(1);}`)
	m := newMachine(p)
	for _, tc := range []struct {
		name    string
		n, want uint64
	}{{"loop", 8, 513}, {"narrow", 1, 1}, {"publish", 1, 513}} {
		m.budget = 10000
		if got, err := m.run(tc.name, tc.n); err != nil || got != tc.want {
			t.Errorf("%s(%d) = %d, %v, want %d", tc.name, tc.n, got, err, tc.want)
		}
	}
	if m.mem["observed"] != 513 {
		t.Fatal(m.mem)
	}
}
