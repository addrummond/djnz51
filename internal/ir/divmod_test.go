package ir

import "testing"

func TestPrivateDivisionPair(t *testing.T) {
	for _, tc := range []struct {
		decl, body string
		fuse       bool
	}{
		{"unsigned long v=input;", "out=digit(v%10); v/=10;", true},
		{"unsigned long v=input;", "out=digit((unsigned char)(v%(5+5))); v=v/10UL;", true},
		{"unsigned long v=input;", "out=digit(v%10); out=v; v/=10;", false},
		{"unsigned long v=input;", "out=digit(v%10); v=input; v/=10;", false},
		{"unsigned long v=input;", "out=digit(v%10); if(input)v/=10;", false},
		{"unsigned long v=input;", "out=digit(v%10); v/=11;", false},
		{"unsigned long v=input;", "out=digit(v%129); v/=129;", false},
		{"long v=input;", "out=digit(v%10); v/=10;", false},
		{"volatile unsigned long v=input;", "out=digit(v%10); v/=10;", false},
		{"unsigned long v=input; unsigned long *volatile p=&v;", "out=digit(v%10); *p=4; v/=10;", false},
	} {
		p, err := Parse([]byte("volatile unsigned char input,out; unsigned char digit(unsigned char d){return 3*d;} void main(void){" + tc.decl + tc.body + "out=v;}"))
		if err != nil {
			t.Fatal(err)
		}
		q := p.FuseDivMod()
		if (q != p) != tc.fuse {
			t.Errorf("%s %s: fused=%v", tc.decl, tc.body, q != p)
		}
		if err := q.Verify(); err != nil {
			t.Fatal(err)
		}
	}
}
