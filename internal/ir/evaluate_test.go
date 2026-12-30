package ir

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestEvaluateTrace(t *testing.T) {
	rng := rand.New(rand.NewSource(8051))
	for j := 0; j < 100; j++ {
		source := fmt.Sprintf(`
   volatile unsigned char reg;
   unsigned int step(unsigned int x) {return (x * %du) ^ %du;}
   unsigned char build(unsigned int x, unsigned char n) {
    unsigned char a[4];
    for (unsigned char k=0;k<4;k++) {x=step(x);a[k]=x>>8;}
    return a[n]+a[3-n];
   }
   unsigned char mask(unsigned char x,unsigned char pin,unsigned char set){
    if(set)return x|(1u<<pin);
    return x&~(1u<<pin);
   }
   void main(void) {
    reg = 1; reg = 2;
    reg = build(%du,%d);
    reg = mask(reg,%d,%d);
   }`, rng.Intn(65536), rng.Intn(65536), rng.Intn(65536), rng.Intn(4), rng.Intn(8), rng.Intn(2))
		p := mustParseIR(t, source)
		q, err := p.Evaluate()
		if err != nil || len(q.Funcs) != 1 {
			t.Fatalf("case %d: %v, %s", j, err, source)
		}
		var want []access
		for k, prog := range []*Program{p, q} {
			m := newMachine(prog)
			if _, err := m.run("main"); err != nil {
				t.Fatal(err)
			}
			if k == 0 {
				want = m.trace
			} else if !slices.Equal(want, m.trace) || len(m.trace) != 5 {
				t.Fatalf("case %d: %v vs %v", j, want, m.trace)
			}
		}
	}
}

func TestEvaluateRollback(t *testing.T) {
	for _, body := range []string{
		"p->x=42; reg=4;",
		"p->x=42; p->y=reg;",
		"p->x=42; p->y=global;",
		"p->x=42; __djnz51_nop();",
		"p->x=42; while(1){}",
	} {
		src := "struct plan { unsigned char x,y; }; volatile unsigned char reg; unsigned char global; void update(struct plan *p){" + body + "} void main(){struct plan p={1,2};update(&p);reg=p.x;}"
		p := mustParseIR(t, src)
		before := mustParseIR(t, src)
		q, err := p.Evaluate()
		if err != nil || q != p || !reflect.DeepEqual(p, before) {
			t.Fatalf("partial write survived %s: %v", body, err)
		}
	}
}

func TestEvaluateEscape(t *testing.T) {
	p := mustParseIR(t, `struct plan {unsigned char x;}; volatile unsigned char r;
 void set(struct plan *p) {p->x=8;}
 void use(struct plan *p) {r=p->x;}
 void main(){struct plan p={0};set(&p);use(&p);}`)
	q, err := p.Evaluate()
	if err != nil || q != p {
		t.Fatalf("escaping local must survive: %v", err)
	}
}

func TestEvaluationConstraints(t *testing.T) {
	for _, tc := range []struct{ expr, want string }{
		{"0", "compile-time assertion failed"}, {"v", "cannot establish compile-time assertion"}, {"1/0", "division by zero"}, {"1u<<16", "shift"}, {"spin()", "limit"},
	} {
		p := mustParseIR(t, "volatile unsigned char v; int spin(){while(1){} } void main(){__djnz51_consteval_assert("+tc.expr+");}")
		if _, err := p.Evaluate(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.expr, err)
		}
	}
}

func TestApplyRuntimeConversion(t *testing.T) {
	// A conversion uses X only. Temporary zero may hold a plan pointer.
	p := mustParseIR(t, `
 struct plan {unsigned char mask;};
 [[djnz51::sfr(0xa4)]] volatile unsigned char port;
 void apply(const struct plan *p){port=port | p->mask;}
 void main(){struct plan p={8};apply(&p);}`)
	q, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Funcs) != 1 || len(q.Funcs[0].Locals) != 0 {
		t.Fatal("expected a specialized update with no plan storage")
	}
	for x := 0; x < 256; x++ {
		m := newMachine(q)
		m.read = func(string) (uint64, error) { return uint64(x), nil }
		if _, err := m.run("main"); err != nil {
			t.Fatal(err)
		}
		want := []access{{"port", false, uint64(x)}, {"port", true, uint64(x | 8)}}
		if !slices.Equal(m.trace, want) {
			t.Fatalf("%d: %v", x, m.trace)
		}
	}
}

func TestEvaluatedWrap(t *testing.T) {
	p := mustParseIR(t, `void main(void) {
 __djnz51_consteval_assert(32767+1 == -32768L);
 __djnz51_consteval_assert(8388607 == (__int24)(-8388607-1) - (__int24)1);
 __djnz51_consteval_assert(2147483647L*2L == -2L);
 __djnz51_consteval_assert(9223372036854775807LL+1LL < 0);
 __djnz51_consteval_assert(-(-9223372036854775807LL-1LL) < 0);
 }`)
	if _, err := p.Evaluate(); err != nil {
		t.Fatal(err)
	}
}

func TestEvaluateConstantRecordPointer(t *testing.T) {
	const source = `struct config { unsigned char flags; unsigned char pins[3]; };
 static const struct config cfg={.flags=7,.pins={[2]=9}};
 static unsigned int read(const struct config *p,unsigned char i){
 return p->pins[i]+p->flags;
 }
 void main(void){__djnz51_consteval_assert(read(&cfg,2)==16);}`
	p := mustParseIR(t, source)
	q, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Tables) != 0 || len(q.Funcs) != 1 {
		t.Fatal("retained compile-time config")
	}
	for _, expr := range []string{
		strings.Replace(source, "const struct config *p", "const volatile struct config *p", 1),
		strings.Replace(source, "static const struct", "static struct", 1),
	} {
		p = mustParseIR(t, expr)
		if _, err := p.Evaluate(); err == nil {
			t.Fatal("folded volatile or mutable configuration")
		}
	}
}
