package ir

import (
	"fmt"
	"strings"
	"testing"
)

// C11 7.17.7.4 forbids release on failure. Rows are success orders,
// columns are failure orders in the order used by stdatomic.h.
func TestAtomicOrderMatrix(t *testing.T) {
	check := func(op, args string, valid bool) {
		t.Helper()
		src := "_Atomic(int) x; int expected; void main(void){__djnz51_atomic_" + op + "_explicit(&x," + args + ");}"
		err := CheckUnit(Unit{Source: []byte(src)})
		if (err == nil) != valid || err != nil && !strings.Contains(err.Error(), "order") {
			t.Errorf("%s: valid=%v got %v", src, valid, err)
		}
	}
	pairs := []string{"100000", "110000", "111000", "100000", "111000", "111001"}
	for s, row := range pairs {
		check("load", fmt.Sprint(s), s != 3 && s != 4)
		check("store", fmt.Sprint("1,", s), s == 0 || s == 3 || s == 5)
		check("exchange", fmt.Sprint("1,", s), true)
		for f, ok := range row {
			for _, op := range []string{"compare_exchange_strong", "compare_exchange_weak"} {
				check(op, fmt.Sprintf("&expected,1,%d,%d", s, f), ok == '1')
			}
		}
	}
}

// Conversion may invoke software floating-point helpers. It must finish
// before masking interrupts, even when a CAS fails.
func TestAtomicConversionsOutsideMask(t *testing.T) {
	prog := mustParseIR(t, `_Atomic(float) x;volatile int n;float expected;
 void main(void){
 __djnz51_atomic_store(&x,n);
 __djnz51_atomic_exchange(&x,n);
 __djnz51_atomic_compare_exchange_strong(&x,&expected,n);
 }`)
	entries := 0
	for _, f := range prog.Funcs {
		if f.Name != "main" {
			continue
		}
		masked := false
		for _, i := range f.Code {
			if i.Atomic != nil {
				switch i.Atomic.Phase {
				case "enter":
					masked = true
					entries++
				case "leave":
					masked = false
				}
			}
			if masked && i.Op == OpCall {
				t.Errorf("call to %s with EA masked", i.Name)
			}
		}
		if masked {
			t.Error("unbalanced masking")
		}
	}
	if entries != 3 {
		t.Fatalf("got %d masked transfers", entries)
	}
}
