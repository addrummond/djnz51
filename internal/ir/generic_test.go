package ir

import (
	"strings"
	"testing"
)

func TestGenericSelection(t *testing.T) {
	mustParseIR(t, `
 typedef unsigned char byte;
 char c; char buffer[4]; byte u; short s; _Bool b;
 struct S {short x;}; struct S obj;
 _Static_assert(_Generic(c, char:1, byte:0));
 _Static_assert(_Generic((s), short:1, int:0));
 _Static_assert(_Generic(+s, short:0, int:1));
 _Static_assert(_Generic((byte)1, char:0, byte:1));
 _Static_assert(_Generic(b, byte:0,_Bool:1));
 _Static_assert(_Generic(obj.x,short:1));
 _Static_assert(_Generic(obj,struct S:1));
 _Static_assert(_Generic("x",char *:1));
 _Static_assert(_Generic(&c,char *:1));
 _Static_assert(_Generic((void *)0,void *:1));
 _Static_assert(_Generic((const char *)0,const char *:1,char *:0));
 _Static_assert(_Generic(buffer+1,char *:1));
 _Static_assert(_Generic(&buffer[1],char *:1));
 _Static_assert(_Generic(1UL,default:1,int:0));
 _Static_assert(3*_Generic(0,int:1+2)==9);
 _Static_assert(_Generic(_Generic(1,int:u),byte:1));
 void main(void){}
 `)
}
func TestInvalidGenericSelection(t *testing.T) {
	for _, tc := range []struct{ expr, msg string }{
		{"0,int:1,signed int:2", "duplicate compatible"},
		{"0,default:1,default:2", "duplicate default"},
		{"0,short:1", "no matching"},
		{"0,int:1,void:0", "complete"},
		{"0,int:1,default:(int[2])1", "invalid generic"},
		{"0,int:1,default:(int*)1.0", "invalid generic"},
		{"0,int:1,default:((void*)0)[0]", "invalid generic"},
		{"0,int:1,int[]:0", "complete"},
		{"0,int:1,struct Missing:0", "complete"},
		{"0,int:1,int(void):0", "complete"},
		{"0,int:1,int (*)[a]:0", "variably modified"},
		{"0,int:1,int[2]:0,signed[2]:3", "duplicate compatible"},
		{"0,int:1,default:undeclared", "undeclared"},
		{"0,int:", "empty"},
	} {
		_, err := Parse([]byte("void main(void){int a=_Generic(" + tc.expr + ");}"))
		if err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%s: %v", tc.expr, err)
		}
	}
}

func TestGenericComposite(t *testing.T) {
	mustParseIR(t, `
 typedef int Matrix[2][3];
 Matrix a;
 int *restrict rp;
 _Static_assert(_Generic(rp,int *:1,int *restrict:0));
 _Static_assert(_Generic(&rp,int *restrict *:1,int **:0));
 struct S {int x;};
 int get(struct S s){return s.x;}
 int first(int *p){return *p;}
 _Static_assert(_Generic(first,int (*)(int[]):1));
 _Static_assert(_Generic(get,int (*)(struct S):1,int (*)(int):0));
 _Static_assert(_Generic(a,Matrix:0,int (*)[3]:1));
 _Static_assert(_Generic(get,int (*)(struct S):1));
 _Static_assert(_Generic(&a,int (*)[2][3]:1));
 void main(void){_Generic(0,int:a[0][1])=2;}
 `)
}

func TestGenericNoEffects(t *testing.T) {
	p := mustParseIR(t, `
 volatile int sensor;
 int missing(void);
 int read(void){return _Generic(sensor,int:7,default:read()+sensor+missing());}
 volatile int result;
 void main(void){result=read();}
 `)
	for _, f := range p.Funcs {
		if f.Recursion != nil {
			t.Fatal("spurious recursive frame")
		}
		for _, i := range f.Code {
			if i.Name == "sensor" || i.Name == "missing" || i.Op == OpCall && f.Name == i.Name {
				t.Fatalf("unevaluated arm emitted %v", i)
			}
		}
	}
}
