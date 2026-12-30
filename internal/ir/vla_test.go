package ir

import (
	"strings"
	"testing"
)

func TestArrayScope(t *testing.T) {
	for _, tc := range []struct{ body, msg string }{
		{"goto enter; char a[n]; enter:;", "goto enters"},
		{"switch(n){char a[n];case 1: break;}", "switch enters"},
		{"int a[n]={1};", "initializer"},
		{"static int a[n];", "constant expression"},
		{"int a[0];", "array size"},
		{"int a[32767+1];", "signed overflow"},
		{"int a[n]; _Static_assert(sizeof a>0);", "constant expression"},
	} {
		_, err := Parse([]byte("volatile int n; void main(void){" + tc.body + "}"))
		if err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%s: %v", tc.body, err)
		}
	}
	mustParseIR(t, "volatile int n; void main(void){again:; char a[n]; if(n)goto again;}")
}

func TestArrayReservation(t *testing.T) {
	p := mustParseIR(t, `volatile unsigned char input,output;
 void main(void){
 unsigned char n=(input&7)+1;
 unsigned char small[n];
 small[n-1]=input;
 output=small[n-1];
 }`)
	for _, f := range p.Funcs {
		for _, o := range f.Objects {
			if strings.HasSuffix(o.Name, ".small") {
				if o.Size != 8 {
					t.Fatalf("reservation=%d, expected 8", o.Size)
				}

				return
			}
		}
	}
	t.Fatal("array not found")
}
