package ir

import (
	"strings"
	"testing"
)

func TestParserRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"for header", "void main(void) { for(int i = ; i < 5; ++i) { int x; } break; }", []string{"expected identifier", "break outside"}},
		{"labels", "void f(void) {goto a; goto b;} void main(void) { break; }", []string{"undefined label \"a\"", "undefined label \"b\"", "break outside"}},
		{"eof", "void main(void) { if(1) { {", []string{"expected \"}\""}},
		{"globals", "int a = ;\nint b = ;", []string{"1:9: expected identifier", "2:9: expected identifier"}},
		{"nested", "void main(void) {\n if (1) { break; continue; }\n x = 2;\n}", []string{"2:11: break outside", "2:18: continue outside", "3:2: undeclared object"}},
		{"semicolon", "void main(void) { int a = 1\n a = ;\n break; }", []string{"2:2: expected \";\"", "2:6: expected identifier", "3:2: break outside"}},
		{"function", "void bad(int a, int a) { int x; return; }\nvoid main(void) { break; }", []string{"1:21: duplicate parameter", "2:19: break outside"}},
		{"constants", "int a = 1/0;\nvoid main(void) { int x = sizeof(!); break; }", []string{"1:9: division by zero", "2:35: expected identifier", "2:38: break outside"}},
		{"conditional", "void main(void) { int x = (1+) ? 2 : 3; break; }", []string{"expected identifier", "break outside"}},
		{"markers", "#line 10 \"a.h\"\nint x = ;\n#line 30 \"main.c\"\nint y = ;", []string{"a.h:10:9:", "main.c:30:9:"}},
		{"quoted splice", "\"bad\\\nstill bad\nint x = ;", []string{"1:1: unterminated quoted literal", "3:9: expected identifier"}},
		{"lex", "#bad\n#line garbage\nint a = ;", []string{"1:1: preprocessor", "2:1: invalid source marker", "3:9: expected identifier"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := Parse([]byte(tc.source))
			if prog != nil || err == nil {
				t.Fatalf("got %v, %v", prog, err)
			}
			lines := strings.Split(err.Error(), "\n")
			if len(lines) != len(tc.want) {
				t.Fatalf("got %v, want %v", lines, tc.want)
			}
			for i, w := range tc.want {
				if !strings.Contains(lines[i], w) {
					t.Errorf("got %q, want %q", lines[i], w)
				}
			}
		})
	}
}

func TestRecoveryAcrossUnits(t *testing.T) {
	prog, err := ParseUnits([]Unit{{Name: "a.c", Source: []byte("int a = ;")}, {Name: "b.c", Source: []byte("int b = ;")}})
	if prog != nil || err == nil || !strings.HasPrefix(err.Error(), "a.c:1:9:") || !strings.Contains(err.Error(), "\nb.c:1:9:") {
		t.Fatalf("got %v, %v", prog, err)
	}
}

func TestCheckUnitDiagnosticLimit(t *testing.T) {
	err := CheckUnit(Unit{Source: []byte(strings.Repeat("int a = ;", maxDiagnostics+1))})
	if err == nil || strings.Count(err.Error(), "expected identifier") != maxDiagnostics {
		t.Fatal(err)
	}
}

func FuzzParserRecovery(f *testing.F) {
	for _, src := range []string{"int int a;", "struct U;int n=sizeof(struct U);", "int f(int);char f(int);", "int a[]={1;", "int x=((1);"} {
		f.Add(src)
	}
	for _, s := range []string{"int a = ;", "void main(void){if(x){break;}else{} }", "int x=1?2:3;", "struct s{int x;};", "for(;;){break;}", "int a[2]={1,2};", "int x = sizeof(1);", "static_assert(1);",
		"struct S{unsigned a:3,b:5;}; struct S a[2]={{1,2},{3,4}};",
		"int rows[][2]={[2][1]=1, {2,3}};", "int y=sizeof((int[]){1,2});", "int z=(int[2]){1,2}[0];", "int *p=0; if(p) *p++=5;",
		"void *v; int *p=(int*)v; *(p+2)=1;", "struct S{int x;};struct S *a;int f(){return a->x;}",
		"typedef struct{int x;} S; S f(S s){return s;} void main(){S a=f((S){3});a=f(a);}",
		"struct S{int a;};struct S v[2];void f(struct S *p){p[1]=v[0];*p=*p;}",
		"typedef int (*Op)(int);int f(int x){return x;}Op a=f;int g(Op b){b=a;return b(1);}",
		"void (*cb)(void);void f(void (*g)(int)){g(0);cb();}",
		"typedef unsigned __djnz51_va_list; void f(int n,...){__djnz51_va_list ap;__djnz51_va_start(ap,n);n=__djnz51_va_arg(ap,int);}",
		"long long f(...){return 1ULL<<62;} void main(){f(1,2,3);}",
		"void f(void *p){*(int *)p=3;}", "unsigned *p;unsigned *q;int n=p-q;"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, src := range []string{s, "void main(void){" + s + ";}", "int x = " + s + ";"} {
			CheckUnit(Unit{Source: []byte(src)})
		}
		if err := CheckUnit(Unit{Source: []byte("int recovered=1;")}); err != nil {
			t.Fatalf("diagnostic state leaked: %v", err)
		}
	})
}
