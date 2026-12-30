package ir

import (
	"reflect"
	"testing"
)

func TestBitwisePromotions(t *testing.T) {
	m := newMachine(mustParseIR(t, `
   unsigned char b;
   unsigned int u;
   unsigned long promoted;
   unsigned long inverted;
   unsigned long wide;
   int ordering;
   int truth;
   int positive;
   int comparison;
   void main(){
      b=0xa5;
      u=0xabcdU;
      promoted=~b;
      inverted=~u;
      wide=~0x10000001UL | 3 ^ 1;
      ordering=8 | 4 ^ 15 & 2 == 2;
      truth=!0x10000UL + !!0xffffU + !false;
      positive=+b << 1+1;
      comparison=(~b < 0) + (~u > 0);
   }
 `))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]uint64{
		"promoted": 0xffffff5a, "inverted": 0x5432, "wide": 0xeffffffe, "ordering": 13,
		"truth": 2, "positive": 660, "comparison": 2,
	} {
		if got := m.mem[name]; got != want {
			t.Errorf("%s=%#x, want %#x", name, got, want)
		}
	}
}

func TestBitwiseUpdates(t *testing.T) {
	m := newMachine(mustParseIR(t, `
  volatile unsigned char index;
  volatile unsigned char buf[2];
  unsigned int mask;
  unsigned long n;
  void main(){
      buf[index] |= 0xc1;
      buf[index] &= 0x7f;
      buf[index] ^= 0x1ff;
      mask=0x8000U;
      mask>>=15;
      n=mask;
      n<<=31;
      n|=0x100UL;
      n^=0x800000ffUL;
      n&=0x1fe;
  }
 `))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["n"] != 0x1fe || m.mem["mask"] != 1 {
		t.Fatalf("bad updates %+v", m.mem)
	}
	want := []access{
		{"index", false, 0}, {"buf[0]", false, 0}, {"buf[0]", true, 0xc1},
		{"index", false, 0}, {"buf[0]", false, 0xc1}, {"buf[0]", true, 0x41},
		{"index", false, 0}, {"buf[0]", false, 0x41}, {"buf[0]", true, 0xbe},
	}
	if !reflect.DeepEqual(m.trace, want) {
		t.Errorf("volatile trace %+v, want %+v", m.trace, want)
	}
}

func TestOperatorLexing(t *testing.T) {
	var errs diagnostics
	toks := errs.lex("a&&b||c<<=2>>=3&=4^=5|=6", "")
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	var got []string
	for _, tok := range toks {
		got = append(got, tok.Text)
	}
	want := []string{"a", "&&", "b", "||", "c", "<<=", "2", ">>=", "3", "&=", "4", "^=", "5", "|=", "6", ""}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tokens %v, want %v", got, want)
	}
}
