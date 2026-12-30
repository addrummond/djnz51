package ir

import (
	"math"
	"strings"
	"testing"
)

func TestLongLongTypes(t *testing.T) {
	mustParseIR(t, `
 static_assert(sizeof(long long) == 8);
 static_assert(sizeof(int long signed long) == 8);
 static_assert(sizeof(long unsigned long int) == 8);
 static_assert(sizeof(unsigned long const long int) == 8);
 static_assert(sizeof(1ll)==8 && sizeof(1LLU)==8);
 static_assert(sizeof(2147483648)==8 && sizeof(2147483648L)==8);
 static_assert(sizeof(0x80000000)==4 && sizeof(0x80000000L)==4);
 static_assert(sizeof(0x100000000U)==8 && sizeof(4294967296UL)==8);
 static_assert(0xffffffffffffffff == 18446744073709551615ULL);
 static_assert(0x8000000000000000ll > 9223372036854775807LL);
 static_assert(0xffffffffUL + 1LL == 4294967296LL);
 static_assert(-1LL < 1UL && -1LL > 1ULL);
 static_assert((unsigned long long)(signed char)-1 == ~0ULL);
 static_assert((long long)(unsigned long)-1 == 4294967295);
 static_assert((long long)(-1L) >> 63 == -1);
 static_assert((1ULL<<63)>>63 == 1);
 static_assert(((1ULL<<63)<<1) == 0);
 static_assert(~0ULL / 3 == 0x5555555555555555ULL && ~0ULL % 7 == 1);
 static_assert((1ULL<<63)%~0ULL == 1ULL<<63);
 static_assert((~0ULL)*(~0ULL)==1);
 static_assert((-9223372036854775807LL-1LL) / 2 == -4611686018427387904LL);
 static_assert((1LL<<62) * -2 == -9223372036854775807LL-1LL);
 static_assert(1 ? 1LL : 1LL/0);
 void main(){}
 `)
}

func TestLongLongDiagnostics(t *testing.T) {
	for _, expr := range []string{
		"9223372036854775807LL+1", "(-9223372036854775807LL-1)-1",
		"(-9223372036854775807LL-1)*-1", "-1*(-9223372036854775807LL-1)",
		"(-9223372036854775807LL-1)/-1", "(-9223372036854775807LL-1)%-1",
		"4294967296LL*4294967296LL", "1LL<<63", "4LL<<62",
	} {
		if _, err := Parse([]byte("long long n=" + expr + "; void main(){}")); err == nil || !strings.Contains(err.Error(), "overflow") {
			t.Errorf("%s: %v", expr, err)
		}
	}
	for _, decl := range []string{
		"signed unsigned long long n;", "short long long n;", "long long long n;",
		"long long n=1LL<<64;", "long long n=1ULL >> ~0ULL;",
		"enum {n=~0ULL, m};", "const signed char a[]={~0ULL};",
		"char a[0x100000001ULL];", "unsigned long long x[8192];",
		"long long n=9223372036854775808LL;", "unsigned long long n=18446744073709551616ULL;",
	} {
		if _, err := Parse([]byte(decl + " void main(){}")); err == nil {
			t.Errorf("accepted %s", decl)
		}
	}
}

func TestLongLongValues(t *testing.T) {
	prog := mustParseIR(t, `
 typedef unsigned long long U;
 typedef long long I;
 U table[3]={0xffffffffffffffffULL,1,0xdeadbeef12345678ULL};
 struct Payload { char tag; U value; };
 struct Payload packet={1,1ULL<<63};
 U quotient,remainder,high,third,product,folded;
 I negative,signed_rem;
 int selected,less;
 U bump(U x){return x+1;}
 void main(){
 U *p=table;
 quotient=p[0]/3;
 remainder=p[0]%7;
 high=packet.value>>63;
 less=packet.value<table[0];
 third=*(p+2);
 product=third*table[0];
 negative=(I)packet.value/3;
 signed_rem=(I)packet.value%3;
 folded=(~0ULL/3) + (~0ULL > 1ULL) + (~0ULL >> 63);
 switch(bump(0xdeadbeef12345677ULL)){
 case 0x12345678UL:selected=1;break;
 case 0xdeadbeef12345678ULL:selected=2;break;
 }
 }`)
	folded, _ := prog.FoldConstants()
	for _, variant := range []*Program{prog, folded, folded.BindArguments()} {
		if err := variant.Verify(); err != nil {
			t.Fatal(err)
		}
		m := newMachine(variant)
		if _, err := m.run("main"); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]uint64{
			"quotient": math.MaxUint64 / 3, "remainder": 1, "high": 1, "less": 1,
			"third": 0xdeadbeef12345678, "product": 0x21524110edcba988,
			"folded": math.MaxUint64/3 + 2, "selected": 2,
			"negative": math.MaxUint64 + 1 + math.MinInt64/3, "signed_rem": math.MaxUint64 - 1,
		} {
			if got := m.mem[name]; got != want {
				t.Errorf("%s=%#x, want %#x", name, got, want)
			}
		}
	}
}
