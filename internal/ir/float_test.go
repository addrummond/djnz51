package ir

import (
	"strings"
	"testing"
)

func TestFloatLanguage(t *testing.T) {
	p, err := Parse([]byte(`
 typedef __float24 F;
 static_assert(sizeof(double)==6 && sizeof(long double)==6);
 static_assert(_Generic(1.0, double:1, long double:0));
 static_assert(_Generic(1.0f+1.0L, double:0, long double:1));
 static_assert(1.0+0x1p-39>1.0 && 1.0+0x1p-40==1.0);
 static_assert(0x1p-165>0 && 0x1p-166==0);
 static_assert((1.0+0x1p-39)*(1.0+0x1p-39)==1.0+0x1p-38);
 _Static_assert(sizeof(float)==4 && sizeof(F)==3,"layout");
 static_assert(_Generic((F)1.5+1, F:1, default:0));
 static_assert(_Generic((F)1.5+1.0f, float:1, default:0));
 static_assert(1.5e+1F==0x1.ep3f && .5f==5.e-1f);
 static_assert((int)-3.75f==-3 && !(-0.0f));
 static_assert((F)0x1.0001p0f==1);
 static_assert((F)0x1.0003p0f==0x1.0004p0f);
 static_assert((F)0x1p-141!=0 && (F)0x1p-142==0);
 static_assert(0x1p-149f!=0 && 0x1p-150f==0);
 static_assert((F)0x1.00010001p0==0x1.0002p0);
 static_assert((F)0xffffffffffffffffULL==0x1p64);
 static_assert((float)0x8000008000000001ULL==0x1.000002p63f);
 static_assert((1.0f/0.0f)>0 && (0.0f/0.0f)!=0);
 volatile float x;
 volatile F y;
 void main(void){x=3.0f*0.25f;y=-(F)1.0/2;}
 `))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Funcs) != 1 {
		t.Fatal("constant arithmetic retained runtime routines")
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["x"] != 0x3f400000 || m.mem["y"] != 0xbf0000 {
		t.Fatal(m.mem)
	}
}

func TestInvalidFloat(t *testing.T) {
	for _, stmt := range []string{"long long double x;", "signed double x;", "double x=1.0LL;", "float x=2.e+f;", "float a[1.5f];", "float x=1.5f%1;", "float x=~1.0f;", "float x=1<<2.0f;", "int a[2];a[0.0f]=1;", "switch(1.0f){}", "int a=1.0f|2;", "double x=1.0%2;"} {
		if _, err := Parse([]byte("void v(int x,...){} void main(void){" + stmt + "}")); err == nil {
			t.Errorf("accepted %s", stmt)
		}
	}
}
func TestFloatInterruptFrames(t *testing.T) {
	p, err := ParseUnitsWithInterrupts([]Unit{{Source: []byte("volatile __float24 a,b;void main(void){a++;}void tick(void){b++;}")}}, map[int]string{0: "tick"})
	if err != nil {
		t.Fatal(err)
	}
	var adds int
	for _, f := range p.Funcs {
		if strings.HasPrefix(f.Name, "__fp24_add") {
			adds++
		}
	}
	if adds != 2 {
		t.Fatal("missing private arithmetic frames")
	}
}
