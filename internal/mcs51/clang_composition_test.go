package mcs51

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Compare observable bytes from the same C functions on the host and
// simulated target. Use only byte values and intermediates representable
// by both int types. Pointer representations never enter the result.
func TestClangComposition(t *testing.T) {
	if os.Getenv("DJNZ51_TEST_CLANG") != "1" {
		t.Skip("set DJNZ51_TEST_CLANG=1 for native differential testing")
	}
	const common = `
 typedef unsigned char B;
 typedef B (*Op)(B);
 typedef B Row[4];
 struct Pair {B x,y;};
 B inc(B x){return x+1;}
 B flip(B x){return x^0x95;}
 void replace(Op *slot,Op op){*slot=op;}
 `
	var native strings.Builder
	native.WriteString("#include <stdio.h>\n" + common)
	var funcs []string
	for seed := range 32 {
		r := rand.New(rand.NewSource(int64(seed)))
		depth := 2 + r.Intn(5)
		var code strings.Builder
		fmt.Fprintf(&code, `
 B probe%d(B i){
 Row m[2]={{1,%d,3,4},{5,6,%d,8}};
 Row *rows=m;
 B j=(i>>%d)&1;
 B *p1=&rows[j][i&3];
 `, seed, r.Intn(256), r.Intn(256), r.Intn(8))
		for k := 2; k <= depth; k++ {
			fmt.Fprintf(&code, "B %sp%d=&p%d;\n", strings.Repeat("*", k), k, k-1)
		}
		lhs := fmt.Sprintf("%sp%d", strings.Repeat("*", depth), depth)
		if r.Intn(2) == 1 {
			lhs = fmt.Sprintf("p%d%s", depth, strings.Repeat("[0]", depth))
		}
		fmt.Fprintf(&code, `
 Op ops[2]={inc,flip};
 replace(&ops[j],(i&%d)?inc:flip);
 %s+=i;
 struct Pair a={m[j][i&3],i},b={i,%d};
 B v=(j?a:b).x;
 return ops[(i>>%d)&1](v+%s+b.y);
 }
 `, 1<<r.Intn(8), lhs, r.Intn(256), r.Intn(8), lhs)
		funcs = append(funcs, code.String())
		native.WriteString(code.String())
	}
	native.WriteString("int main(void){\n")
	inputs := make([]byte, 256)
	for i := range inputs {
		inputs[i] = byte(i)
	}
	for seed := range funcs {
		fmt.Fprintf(&native, "for(int i=0;i<256;i++)putchar(probe%d(i));\n", seed)
	}
	native.WriteString("return 0;}\n")
	exe := filepath.Join(t.TempDir(), "reference")
	cmd := exec.Command("clang", "-std=c11", "-pedantic-errors", "-O2", "-x", "c", "-", "-o", exe)
	cmd.Stdin = strings.NewReader(native.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clang: %v\n%s", err, out)
	}
	want, err := exec.Command(exe).Output()
	if err != nil || len(want) != len(inputs)*len(funcs) {
		t.Fatalf("reference returned %d bytes: %v", len(want), err)
	}
	for seed, fn := range funcs {
		t.Run(fmt.Sprintf("seed_%d", seed), func(t *testing.T) {
			src := common + fn + fmt.Sprintf(`
 volatile B command,sample,response;
 void main(void){while(1){if(command==3){while(1){}}response=probe%d(sample);}}`, seed)
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatalf("%v\n%s", err, src)
			}
			runStorage(t, src, out, inputs, want[seed*256:(seed+1)*256])
		})
	}
}
