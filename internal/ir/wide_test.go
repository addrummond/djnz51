package ir

import (
	"reflect"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/cpp"
)

func TestUnsignedLong(t *testing.T) {
	p := mustParseIR(t, `
 struct Counter { unsigned char header; unsigned long int n; bool active; };
 struct Counter data;
 long unsigned q;
 unsigned long r;
 unsigned long product;
 unsigned long mask;
 unsigned long high;
 unsigned long negative;
 unsigned long positive;
 unsigned int low;
 unsigned int word;
 unsigned int signed_product;
 bool wide_test;
 bool order;
 void main() {
  data.n = 4294967295UL;
  r=data.n % 10;
  q=data.n;
  q/=10;
  product=q*10+r;
  mask=product & 0xf0f0f0f0;
  data.n+=1;
  data.active=data.n;
  high=1lu<<31;
  wide_test=high;
  low=product;
  negative=-1;
  positive=low;
  order=negative>positive;
  word=65535U;
  word*=2;
  word%=100;
  signed_product=5 + -2*4;
 }
 `)
	if len(p.Objects) != 1 || p.Objects[0].Size != 6 {
		t.Fatal(p.Objects)
	}
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	want := map[string]uint64{
		"data.n": 0, "data.active": 0, "q": 429496729, "r": 5, "product": 4294967295,
		"mask": 0xf0f0f0f0, "high": 1 << 31, "negative": 4294967295, "positive": 65535,
		"low": 65535, "word": 34, "signed_product": 65533, "wide_test": 1, "order": 1,
	}
	if !reflect.DeepEqual(m.mem, want) {
		t.Fatalf("got %v want %v", m.mem, want)
	}
}

func TestC23BooleansAndLiterals(t *testing.T) {
	p := mustParseIR(t, `
 static const unsigned char bits[2]={0b1010,0B0101U};
 unsigned long all = 0UL;
 bool flag=false;
 _Bool check();
 bool check(void) {return true;}
 void main() {
  flag=check();
  all=bits[flag] + 0b1UL;
  flag=false;
  all+=bits[flag];
 }
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["all"] != 16 || m.mem["flag"] != 0 {
		t.Fatal(m.mem)
	}
}

func TestCompoundIndexEvaluatedOnce(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 volatile char index;
 volatile unsigned char buf[2];
 void main(void) { buf[index]+=300; }
 `))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	want := []access{{"index", false, 0}, {"buf[0]", false, 0}, {"buf[0]", true, 44}}
	if !reflect.DeepEqual(m.trace, want) {
		t.Fatalf("got %v want %v", m.trace, want)
	}
}

func TestWideDiagnostics(t *testing.T) {
	for _, s := range []string{
		"18446744073709551616ULL", "1UU", "0b2", "0b", "9223372036854775808L", "9223372036854775808LL", "1lL",
	} {
		if _, err := Parse([]byte("unsigned long n; void main() { n=" + s + "; }")); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	for _, s := range []string{
		"bool true;void main(){}", "void main(){main(1);}",
		"unsigned char f(unsigned long *n);void main(){char a[3]; f(a);}",
	} {
		if _, err := Parse([]byte(s)); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	for s, msg := range map[string]string{"1UL/0": "division by zero", "2u%0": "division by zero", "1UL<<32": "invalid shift", "1u>>16": "invalid shift"} {
		m := newMachine(mustParseIR(t, "unsigned long n; void main() { n="+s+"; }"))
		if _, err := m.run("main"); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("running %s got %v", s, err)
		}
	}
}

func TestVerifyWideOperands(t *testing.T) {
	for _, tc := range []struct {
		typ   Type
		op    Operation
		value uint64
	}{{Byte, OpMul, 256}, {Byte, OpDiv, 2}, {Uint, OpMul, 65536}, {Byte, OpMod, 1}} {
		p := Program{Funcs: []Func{{Name: "main", Temps: []Type{tc.typ, tc.typ}, Code: []Inst{
			{Op: OpConst, Dst: 0, Value: tc.value}, {Op: tc.op, Dst: 1, X: 0, Y: 0}, {Op: OpRet, X: -1},
		}}}}
		if err := p.Verify(); err == nil {
			t.Errorf("accepted %+v", tc)
		}
	}
}

// TestFormatIR checks glyphs independently of instruction selection.
func TestFormatIR(t *testing.T) {
	src, err := cpp.Process("../../benchmarks/format/format.c", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(mustParseIR(t, string(src)+`
  void main(){ format_request(1,0); }
 `))
	request := func(op, arg uint64) byte {
		t.Helper()
		v, err := m.run("format_request", op, arg)
		if err != nil {
			t.Fatal(err)
		}
		return byte(v)
	}
	for _, tc := range []struct {
		v, dps uint64
		text   string
	}{
		{0, 0, "0"}, {1, 2, "0.01"}, {4294967295, 9, "4.294967295"},
	} {
		m.budget = 10000
		for _, shift := range []uint{24, 16, 8, 0} {
			request(1, (tc.v>>shift)&255)
		}
		request(2, tc.dps)
		request(4, 0x42)
		want := []byte{0xa5}
		for _, ch := range tc.text {
			if ch == '.' {
				want = append(want, 0x47)
			} else {
				want = append(want, byte(1+5*(ch-'0')))
			}
		}
		want = append(want, 0x42, 0)
		for j, w := range want {
			if got := request(6, uint64(j)); got != w {
				t.Fatalf("%q index %d got %d want %d", tc.text, j, got, w)
			}
		}
		if got := request(6, 14); got != 0x5a {
			t.Fatalf("bad guard %x", got)
		}
	}
}

func TestSignedDivision(t *testing.T) {
	m := newMachine(mustParseIR(t, `
	int q; int r;
	void divide(int x,int y){ q=x; r=x; q/=y; r%=y; }
	void main(){divide(1,1);}`))
	for _, x := range []int{-32768, -32767, -7, 0, 7, 32767} {
		for _, y := range []int{-32768, -3, -1, 0, 1, 3, 32767} {
			_, err := m.run("divide", uint64(uint16(x)), uint64(uint16(y)))
			if y == 0 || x == -32768 && y == -1 {
				if err == nil {
					t.Errorf("expected undefined division diagnostic for %d/%d", x, y)
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			q, r := int(int16(m.mem["q"])), int(int16(m.mem["r"]))
			if q != x/y || r != x%y {
				t.Errorf("%d/%d gave %d remainder %d", x, y, q, r)
			}
		}
	}
}
