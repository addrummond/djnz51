package mcs51

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Each byte chooses a production. Shorter inputs reduce to ordinary
// subscripts, so the Go minimizer can remove layers of indirection.
type exprChoices []byte

func (c *exprChoices) pick(n int) int {
	if len(*c) == 0 {
		return 0
	}
	b := (*c)[0]
	*c = (*c)[1:]
	return int(b) % n
}

// at returns an lvalue of the element type. base points to the start
// of an array of at least two elements and index is either zero or one.
// Only one copy of index is evaluated, even when it contains i++.
func (c *exprChoices) at(base, index string) string {
	for depth := c.pick(4); depth > 0; depth-- {
		switch c.pick(5) {
		case 0:
			base = "(&" + base + "[0])"
		case 1:
			base = "((" + base + " + 1) - 1)"
		case 2:
			base = "(&*" + base + ")"
		case 3:
			base = "(j ? " + base + " : &" + base + "[0])"
		case 4:
			base = "(_Generic(x, B: " + base + "))"
		}
	}
	var elem string
	switch c.pick(5) {
	case 0:
		elem = base + "[" + index + "]"
	case 1:
		elem = "(" + index + ")[" + base + "]"
	case 2:
		elem = "(*(" + base + " + " + index + "))"
	case 3:
		elem = "(*((" + index + ") + " + base + "))"
	case 4:
		elem = "(&" + base + "[1])[(" + index + ") - 1]"
	}
	for depth := c.pick(4); depth > 0; depth-- {
		switch c.pick(4) {
		case 0:
			elem = "(&" + elem + ")[0]"
		case 1:
			elem = "(*&" + elem + ")"
		case 2:
			elem = "0[&" + elem + "]"
		case 3:
			elem = "(_Generic(x, B: " + elem + "))"
		}
	}
	return elem
}

func expressionProbe(c exprChoices) string {
	base := []string{"a", "p", "(j ? a : p)", "(*pp)"}[c.pick(4)]
	row := c.at(base, "i++")
	field := row + ".v"
	if c.pick(2) != 0 {
		field = "(&" + row + ")->v"
	}
	col := []string{"j", "(j ^ 1)", "(a[j].v[j] & 1)", "(p[j].tag & 1)"}[c.pick(4)]
	lhs := c.at(field, col)
	rhs := c.at("a[j].v", "j")
	op := []string{"+=", "^=", "="}[c.pick(3)]
	// Keep arithmetic within 16-bit signed int range. Weight each
	// destination differently to expose stores to the wrong element.
	return fmt.Sprintf(`
typedef unsigned char B;
typedef struct {B tag; B v[2];} S;
B probe(B x){
 S a[2]={{3,{11,24}},{8,{37,50}}};
 S *p=a;
 S **pp=&p;
 B i=x&1,j=(x>>1)&1;
 B y=%s;
 %s %s (B)(x+y);
 return i*19+a[0].tag+a[0].v[0]*3+a[0].v[1]*5+
        a[1].tag*7+a[1].v[0]*11+a[1].v[1]*13;
}
`, rhs, lhs, op)
}

func sanitizedProbe(t *testing.T, probe string) []byte {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "reference")
	cmd := exec.Command("clang", "-std=c11", "-pedantic-errors", "-Werror=unsequenced",
		"-O1", "-fsanitize=address,undefined,bounds", "-fno-sanitize-recover=all",
		"-x", "c", "-", "-o", exe)
	cmd.Stdin = strings.NewReader(probe + `
#include <stdio.h>
int main(void){
 for(int i=0;i<256;i++) putchar(probe(i));
 return 0;
}
`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clang: %v\n%s", err, out)
	}
	var stderr bytes.Buffer
	run := exec.Command(exe)
	run.Stderr = &stderr
	want, err := run.Output()
	if bytes.Contains(stderr.Bytes(), []byte("runtime error:")) ||
		bytes.Contains(stderr.Bytes(), []byte("ERROR: AddressSanitizer:")) {
		t.Skipf("discarding unsafe reference: %s", &stderr)
	}
	if err != nil || len(want) != 256 {
		t.Fatalf("clang reference returned %d bytes: %v\n%s", len(want), err, &stderr)
	}
	return want
}

func FuzzPointerExpression(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0, 0, 0, 1, 0})
	f.Add([]byte{3, 2, 1, 2, 4, 1, 3, 1, 2, 1, 3, 1, 0, 2, 2, 0, 3, 1, 2, 4, 1, 1, 1})
	f.Add([]byte{2, 1, 4, 1, 2, 2, 0, 0, 3, 2, 2, 3, 3, 1, 0, 0, 0, 2, 1, 3, 2})
	clang := os.Getenv("DJNZ51_TEST_CLANG") == "1"
	f.Fuzz(func(t *testing.T, data []byte) {
		probe := expressionProbe(data)
		src := probe + `
volatile B command,sample,response;
void main(void){while(1){if(command==3){while(1){}}response=probe(sample);}}
`
		t.Log(src)
		var want []byte
		if clang {
			want = sanitizedProbe(t, probe)
		}
		out, err := Compile([]byte(src), false)
		if err != nil {
			t.Fatal(err)
		}
		if clang {
			inputs := make([]byte, 256)
			for i := range inputs {
				inputs[i] = byte(i)
			}
			runStorage(t, src, out, inputs, want)
		}
	})
}
