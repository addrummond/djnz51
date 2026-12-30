package ir

import (
	"reflect"
	"testing"
)

func TestInvalidComposedLvalues(t *testing.T) {
	for _, s := range []string{
		"int x;void main(void){int *const p=&x;int n=*p++;}",
		"int x;void main(void){int *const p=&x;int *q=p++;}",
		"int x;void main(void){int *const p=&x;int *q=++p;}",
		"int x;void main(void){int *const p=&x;int n=*(p+=1);}",
		"int x;int f(int *const p){return *(p)++;}void main(void){f(&x);}",
		"int x;int f(int *const p){return *p++;}void main(void){f(&x);}",
		"int x;void main(void){int *p=&x;int n=*(p*=2);}",
		"void main(void){int a[2];int *p=a++;}",
		"void main(void){int a[2];int *p=++a;}",
		"int x,y;void main(void){int i=1; *(i?&x:&y)++;}",
		"static const int n=2;void main(void){n=3;}",
		"struct S{volatile int x;}; struct S a;void main(void){int *p=&a.x;}",
		"volatile int x;void main(void){int *p=&x;}",
		"volatile int x;void main(void){volatile int *p=&x;int *q=p;}",
		"int x;void main(void){const volatile int *p=&x;*p=4;}",
		"int x;void main(void){int *const p=&x;p=0;}",
		"struct S{const int x;}; struct S s; void main(void){s.x=4;}",
		"struct S{const int x;}; struct S a,b; void main(void){a=b;}",
	} {
		if _, err := Parse([]byte(s)); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}

func TestVolatilePointerSequence(t *testing.T) {
	p := mustParseIR(t, `
 volatile int x;
 void sample(volatile int *p){*p=1;*p=2;*p;(*p)++;}
 void main(void){sample(&x);}
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	want := []access{{"x[0]", true, 1}, {"x[0]", true, 2}, {"x[0]", false, 2}, {"x[0]", false, 2}, {"x[0]", true, 3}}
	if !reflect.DeepEqual(m.trace, want) {
		t.Fatalf("access sequence %v, want %v", m.trace, want)
	}
}
