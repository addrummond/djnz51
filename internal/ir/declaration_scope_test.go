package ir

import (
	"strings"
	"testing"
)

func TestDeclarationConstraints(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`typedef void F(void); struct S { F member; }; struct S s={1};`, "field cannot have function type"},
		{`typedef struct S S; typedef void F(void); struct S { F field; }; S s={sizeof(S)};`, "field cannot have function type"},
		{`extern struct S s={1};`, "incomplete aggregate"},
		{`struct S { int f(void); };`, "field cannot have function type"},
		{`void f(int n){typedef int Row[n]; typedef int Row[n];}`, "variably modified typedef"},
		{`void f(int n){typedef int Row[n]; typedef Row A; typedef Row A;}`, "variably modified typedef"},
		{`void f(int n){typedef int (*P)[n]; typedef int (*P)[n];}`, "variably modified typedef"},
	} {
		if err := CheckUnit(Unit{Source: []byte(tc.src)}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.src, err)
		}
	}
	mustParseIR(t, `
 typedef int Op(int);
 struct S { Op *callback; };
 int add(int a) { return a+1; }
 void main(void) {
    typedef int Row[2]; typedef int Row[2];
    struct S s = {add};
    Row r={0,1}; r[0]=s.callback(1);
 }`)
}

func TestControlStatementScope(t *testing.T) {
	for _, src := range []string{
		"void f(int n){ if(n) n=sizeof(enum {A}); else n=A; }",
		"void f(int n){ do n=sizeof(enum {A}); while(A); }",
	} {
		if err := CheckUnit(Unit{Source: []byte(src)}); err == nil {
			t.Errorf("enumerator escaped an unbraced body in %s", src)
		}
	}
	for _, s := range []string{
		"if (sizeof(enum {A})) n=A; else n=A;",
		"switch (sizeof(enum {A})) {case A: break;}",
		"while (sizeof(enum {A})) {n=A; break;}",
		"do n++; while (sizeof(enum {A}));",
		"for (; sizeof(enum {A});) { n=A; break; }",
	} {
		prefix := "int f(int n){" + s
		if err := CheckUnit(Unit{Source: []byte(prefix + "return n;}")}); err != nil {
			t.Errorf("%s: %v", s, err)
		}
		if err := CheckUnit(Unit{Source: []byte(prefix + "return A;}")}); err == nil {
			t.Errorf("enumerator escaped %s", s)
		}
	}
}

func TestVariablyModifiedScopes(t *testing.T) {
	for _, src := range []string{
		"int (*p)[][n]; (void)sizeof *p;",
		"(void)sizeof(int [][n]);",
		"int (*p)[][n]; p++;",
		"goto label; int (*p)[n]; label: ;",
		"goto label; typedef int (*P)[n]; label: ;",
		"switch(n){int (*p)[n];case 2: break;}",
		"extern int (*p)[n];",
		"int (*p)[*];",
	} {
		if err := CheckUnit(Unit{Source: []byte("void f(int n){" + src + "}")}); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

func TestIdentifierListConstraints(t *testing.T) {
	for _, src := range []string{
		"int f(x);", "int (*fp)(x);", "int f(a,a) int a; {return a;}", "int f(x,y) int x; {return x;}",
		"int f(x) int x,y;{return x;}", "int f(x) int x=1;{return x;}", "int f(x) static int x;{return x;}",
		"int f(x) int x; int x;{return x;}", "int f(char); int f(x) char x;{return x;}",
		"int f(x) float x;{return x;} int f(float);", "int f();int f(short);",
		"typedef int T;int f(a,T) int a,T;{return a;}",
	} {
		if err := CheckUnit(Unit{Source: []byte(src)}); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}
