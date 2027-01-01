package ir

import (
	"strings"
	"testing"
)

func TestPrivateConstraints(t *testing.T) {
	for _, src := range []string{
		"int x;",
		"typedef int f(void);",
		"extern int f(void);",
		"int (*p)(void);",
		"int f(void); int f(void){return 1;}",
		"int f(void){return 1;} [[djnz51::private]] int f(void){return 2;}",
	} {
		if _, err := Parse([]byte("[[djnz51::private]] " + src + " void main(void){}")); err == nil {
			t.Error(src)
		}
	}
	for _, src := range []string{
		"[[djnz51::private(1)]] int f(void); void main(void){}",
		"typedef int F(void); [[djnz51::private]] F *p; void main(void){}",
		"int f(void) [[djnz51::private]] {return 1;} void main(void){}",
		"struct S { [[djnz51::private]] int x; }; void main(void){}",
		"void main(void){[[djnz51::private]] int f(void);}",
	} {
		if _, err := Parse([]byte(src)); err == nil || !strings.Contains(err.Error(), "private") && !strings.Contains(err.Error(), "file-scope") {
			t.Error(src, err)
		}
	}
}

func TestPrivateFunctionTypedef(t *testing.T) {
	_, err := Parse([]byte(`typedef int F(void);
 [[djnz51::private]] F helper;
 [[djnz51::private]] int helper(void){return 1;}
 void main(void){helper();}`))
	if err != nil {
		t.Fatal(err)
	}
}
