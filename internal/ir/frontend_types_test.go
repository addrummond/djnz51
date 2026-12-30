package ir

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestCompositeConstraints(t *testing.T) {
	const head = `typedef int (*Op)(int);
 typedef Op Row[2]; typedef int (*Other)(long);
 int inc(int n){return n+1;} Op m[2][2]; Other other;
 struct A{union {struct{Op a[2]; unsigned x:1;};int z;};};
 const struct A s={0};
 `
	for name, decl := range map[string]string{
		"signature":       "void test(void){m[0][1]=other;}",
		"row":             "void test(void){Op (*p)[3]=m;}",
		"rowParam":        "void use(Op m[][3]);void test(void){use(m);}",
		"discard":         "void test(void){Op *p=&s.a[0];}",
		"indirectDiscard": "void test(void){Op *const *p=0;Op **q=p;}",
		"callbackResult":  "Op get(void){return other;}",
		"throughConst":    "void test(void){*(s.a+1)=inc;}",
		"function":        "void test(void){*m[0][0]=inc;}",
		"bitAddress":      "void test(void){(void)&s.x;}",
		"rvalue":          "void test(void){(void)&(1?inc:inc);}",
		"arrayFunction":   "int bad[2](int);",
		"functionArray":   "int bad(void)[2];",
		"ambiguous":       "struct Bad{union{struct{int value;};int alt;};struct{int value;};};",
		"nested":          "struct Bad{struct{int q[2];};union{int q;int r;};};",
		"incompatible":    "int use(Row *);int use(Op (*)[3]);",
		"arrayQualifier":  "void test(void){Op const (*p)[2]=m;}",
		"atomic":          "void test(void){int *p=0;_Atomic(int) *q=p;}",
		"rowFunction":     "void test(void){Op (*p)[2]=m;(*p)(2);}",
		"funcAddr":        "void test(void){Op **p=&inc;}",
		"arrayAssign":     "void test(void){m[0]=m[1];}",
		"cancelled":       "void test(void){Op *p=0;(void)&(&*p);}",
		"voidArithmetic":  "void test(void){void *p=0;p++;}",
		"incompleteStep":  "void test(void){Op (*p)[]=0;p++;}",
		"incompleteIndex": "void test(void){Op (*p)[]=0;(void)p[0][0];}",
		"incompleteSize":  "void test(void){Op (*p)[]=0;(void)sizeof *p;}",
	} {
		t.Run(name, func(t *testing.T) {
			src := head + decl + "int main(void){return 0;}"
			if _, err := Parse([]byte(src)); err == nil {
				t.Fatalf("accepted %s", decl)
			}
			if os.Getenv("DJNZ51_TEST_CLANG") == "1" && name != "arrayQualifier" {
				c := exec.Command("clang", "-std=c11", "-pedantic-errors", "-x", "c", "-fsyntax-only", "-")
				c.Stdin = strings.NewReader(src)
				if err := c.Run(); err == nil {
					t.Fatalf("Clang accepted %s", decl)
				}
			}
		})
	}
}
func TestCompositeAcrossUnits(t *testing.T) {
	const header = `typedef int Op(int);typedef Op *Row[2];struct S{union{Row m[2];long x;};};`
	_, err := ParseUnits(pair(header+`
 int use(Row *,unsigned);Row *get(struct S *);
 int inc(int i){return i+1;}
 struct S s={.m={{inc,inc},{inc,inc}}};
 void main(void){use(get(&s),1);}`, header+`
 int use(int (*m[][2])(int),unsigned i){return m[i][1](41);}
 int (*(*get(struct S *p))[2])(int){return p->m;}`))
	if err != nil {
		t.Fatal(err)
	}
}
func TestDeadGenericCallbackCycle(t *testing.T) {
	prog := mustParseIR(t, `typedef int (*Op)(int);
 int recurse(int n);struct S{union{Op f;int other;};};struct S s={.f=recurse};
 int recurse(int n){return _Generic(n,int:n+1,default:s.f(n-1));}
 volatile int result;
 void main(void){result=recurse(41);}`)
	for _, f := range prog.Funcs {
		if f.Recursion != nil {
			t.Fatal(f.Recursion)
		}
	}
}

func TestFrontendPromotedLayout(t *testing.T) {
	mustParseIR(t, `typedef struct {
 unsigned char start;
 union { struct { unsigned char a; union { unsigned word; unsigned char data[3]; }; }; unsigned long alt; };
 union { unsigned short s; unsigned char c; };
 unsigned char end;
 } Packet;
 static_assert(sizeof(Packet)==8);
 static_assert(__djnz51_offsetof(Packet,a)==1);
 static_assert(__djnz51_offsetof(Packet,word)==2);
 static_assert(__djnz51_offsetof(Packet,data[2])==4);
 static_assert(__djnz51_offsetof(Packet,alt)==1);
 static_assert(__djnz51_offsetof(Packet,s)==5);
 static_assert(__djnz51_offsetof(Packet,c)==5);
 static_assert(__djnz51_offsetof(Packet,end)==7);
 void main(void){}`)
}
