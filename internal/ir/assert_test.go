package ir

import (
	"strings"
	"testing"
)

func TestAssertHandlerConstraints(t *testing.T) {
	for _, src := range []string{
		"void f(void);",
		"int f(void){return 1;}",
		"void f(int n){}",
		"void f(char *file, unsigned line){}",
		"void f(const char *file, unsigned line, char *expr){}",
		"void f(unsigned line, ...){}",
		"void f(unsigned line, const char *file){}",
		"void *f(void){return 0;}",
		"int f;",
		"typedef void F(void);",
		"void f(void){} [[djnz51::assert_handler]] void g(void){}",
	} {
		err := CheckUnit(Unit{Source: []byte("[[djnz51::assert_handler]] " + src)})
		if err == nil || !strings.Contains(err.Error(), "assert") {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestAssertLineOverflow(t *testing.T) {
	const src = `[[djnz51::assert_handler]] void report(unsigned line){}
void main(void){
#line 65536 "test.c"
 __djnz51_assert("0",0);
}`
	if err := CheckUnit(Unit{Source: []byte(src)}); err == nil || !strings.Contains(err.Error(), "65536 exceeds unsigned int range") {
		t.Fatal(err)
	}
}
