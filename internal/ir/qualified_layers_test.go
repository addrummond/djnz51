package ir

import "testing"

func TestIntermediateQualifiers(t *testing.T) {
	const head = "typedef int *Ptr; int x; Ptr p=&x; "
	for _, src := range []string{
		"void main(void){int *const *q=&p;**q=2;}",
		"void main(void){const Ptr *q=&p;**q=2;}",
		"void set(int *const *p){**p=3;}void main(void){set(&p);}",
		"int *const *q=&p;void main(void){**q=1;}",
		"void main(void){int **a=&p;int *const *b=a;**b=4;}",
	} {
		if _, err := Parse([]byte(head + src)); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
	for _, src := range []string{
		"void main(void){const Ptr *q=&p;*q=0;}",
		"void main(void){int *const *q=&p;q[0]=0;}",
		"void main(void){int *const *q=&p;int **r=q;}",
		"void main(void){int *volatile *q=&p;int **r=q;}",
		"void main(void){const int **q=&p;}",
		"void main(void){int **a=&p;int *const **b=&a;}",
		"void set(int *const *p){*p=0;}void main(void){set(&p);}",
		"void set(int **p);void set(int *const *p){}void main(void){}",
	} {
		if _, err := Parse([]byte(head + src)); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

func TestIncompatibleNestedDeclarators(t *testing.T) {
	for _, src := range []string{
		"int m[2][3];int (*a[1])[4]={m};void main(void){}",
		"void f(int (**p)[3]){} void main(void){int (*q[2])[4];f(q);}",
		"void f(int (*const *p)[3]){p[0]=0;} void main(void){}",
		"void f(int (*p[])[3]); void f(int (*p)[3]){}void main(void){}",
		"typedef struct {int x;} A;typedef struct {int x;} B;A f(A a){return a;}void main(void){B (*cb)(A)=f;}",
		"int *f(void);void main(void){int (*cb)(void)=f;}",
		"int f(void)[2];void main(void){}",
		"int f(void)(int);void main(void){}",
		"int a[3](void);void main(void){}",
		"int (*(*a)[2])[3];extern int (*(*a)[2])[4];void main(void){}",
		"void f(int (*(*a)[2])[3]);void f(int (*(*a)[2])[4]){}void main(void){}",
		"const int *f(void);void main(void){const int *(*cb)(void)=f;int *p=cb();}",
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}
