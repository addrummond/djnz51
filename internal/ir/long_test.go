package ir

import (
	"strings"
	"testing"
)

func TestSignedLong(t *testing.T) {
	m := newMachine(mustParseIR(t, `
	static_assert(sizeof(32768)==4);
	static_assert(sizeof(65535)==4);
	static_assert(sizeof(0xffff)==2);
	static_assert(sizeof(0x10000)==4);
	static_assert(sizeof(1L)==4);
	static_assert((long)0xffffffffUL < 0);
	static_assert((1L-2L) < 65535U);
	static_assert((-2147483647L-1L)>>31 == -1);
	static_assert((0x80000000L >> 31)==1);
	static_assert(0x10000 - 65537 == -1);
	long signed int a=-2147483647L-1L;
	long q;
	long r;
	long shifted;
	int below;
	signed long product(long x, unsigned int y){return x*y;}
	void main(){
		q=a/-3;
		r=a%3;
		shifted=product(-32768,65535u)>>16;
		below=a<65535u;
	}
	`))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]int32{"q": 715827882, "r": -2, "shifted": -32768, "below": 1} {
		if got := int32(m.mem[name]); got != want {
			t.Errorf("%s=%d want %d", name, got, want)
		}
	}
}

func TestLongConstantOverflow(t *testing.T) {
	for _, expr := range []string{"2147483647L+1", "1L<<31", "65536L*65536L", "(-2147483647L-1L)/-1", "(-2147483647L-1L)%-1"} {
		if _, err := Parse([]byte("long n=" + expr + ";void main(){}")); err == nil || !strings.Contains(err.Error(), "overflow") {
			t.Errorf("%s: %v", expr, err)
		}
	}
}
