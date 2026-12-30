package ir

import (
	"strings"
	"testing"
)

func TestTypeof(t *testing.T) {
	mustParseIR(t, `
 typedef struct {int x;} Pair;
 Pair make(void){Pair p={1};return p;}
 typeof(make()) obj;
 extern typeof(int[]) a;
 typeof(a) b={1,2};
 typeof(a) a={1,2,3};
 static_assert(sizeof(a)==6 && sizeof(b)==4);
 const char str[]="bees";
 typeof_unqual(str) copy;
 static_assert(sizeof copy == 5);
 static_assert(sizeof(typeof("hi"))==3);
 static_assert(_Generic((typeof(short))1,short:1,default:0));
 const _Atomic unsigned count;
 typeof(count) other;
 typeof_unqual(count) plain;
 void set(int n,typeof(n) m){plain=n+m;}
 typeof(set) *fp=set;
 void main(void){
  copy[0]='a';
  typeof(obj) s={4};
  typeof(int (*)(int)) fn;
  typeof(int[2][3]) matrix;
  static_assert(sizeof matrix==12);
  fp(s.x,1);
 }`)
}

func TestTypeofDiagnostics(t *testing.T) {
	for _, body := range []string{
		"const int x=1; typeof(x) y=1; y++;",
		"const int *p; typeof_unqual(p) q=p; *q=2;",
		"struct Bits {unsigned b:1;} bits; typeof(bits.b) x;",
		"typeof(missing) x;",
		"typeof(int) unsigned x;",
		"typeof(int) typeof(long) x;",
		"typeof(1.0[0]) x;",
	} {
		if _, err := Parse([]byte("void main(void){" + body + "}")); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	if _, err := Parse([]byte("int n; typeof(int[n]) a; void main(void){}")); err == nil {
		t.Fatal("accepted file-scope VLA")
	}
	_, err := Parse([]byte("struct S{int x:2;} s; typeof(s.x) y; void main(void){}"))
	if err == nil || !strings.Contains(err.Error(), "bit-field") {
		t.Fatal(err)
	}
}

func TestTypeofCheckDoesNotEmit(t *testing.T) {
	var errors diagnostics
	p := frontend{phaseContext: phaseContext{signature: declaration{function: true}, errors: &errors}, decls: map[string]declaration{"n": {typ: Uint, name: "n"}}}
	x := p.checkExpression(syntaxOnly(t, "sizeof(typeof(int[n++]))"), 0)
	if x == nil || len(x.effects) != 1 || len(errors) != 0 {
		t.Fatalf("checked %v, errors %v", x, errors)
	}
}
