package ir

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Both checkExpression and the unevaluated type queries must see the same
// qualifiers. An aggregate qualifies its pointer slots, not their targets.
func TestNestedQualifiers(t *testing.T) {
	const common = `
 typedef unsigned char U;
 typedef struct Item { const U tag; U value; U *ptr; U data[2][3]; } Item;
 typedef struct Row { Item items[2]; U *slots[2][3]; U **deep[2]; } Row;
 struct Frame { Row rows[2]; } frame;
 U cell, *p, **pp;
 volatile U v;
 const U c = 0;
 `
	for _, q := range []string{"", "const", "volatile", "const volatile"} {
		readonly := strings.Contains(q, "const")
		for _, tc := range []struct {
			body string
			ok   bool
		}{
			{"r->items[1].tag = 1;", false},
			{"r->items[1].value = 2;", !readonly},
			{"*r->items[1].ptr = 2;", true},
			{"r->items[1].ptr = &cell;", !readonly},
			{"r->items[1].data[1][1] = 2;", !readonly},
			{"r->slots[1][1] = &cell;", !readonly},
			{"*r->slots[1][1] = 2;", true},
			{"r->deep[1] = pp;", !readonly},
			{"*r->deep[1] = p;", true},
			{"U *a = &r->items[1].value;", q == ""},
			{"U **a = &r->slots[1][1];", q == ""},
			{"U ***a = &r->deep[0];", q == ""},
			{"U *a = &r->items[1].data[1][2];", q == ""},
			{"U **a = &r->items[1].ptr;", q == ""},
			{"U *const volatile *a = &r->slots[1][1];", true},
			{"U *const volatile *a = &r->items[1].ptr;", true},
			{"U **const volatile *a = &r->deep[1];", true},
			{"r->items[0].ptr = &v;", false},
			{"r->items[0].ptr = &c;", false},
			{fmt.Sprintf(`_Static_assert(_Generic(&r->items[1].value, %s U *:1, default:0), "leaf");`, q), true},
			{fmt.Sprintf(`_Static_assert(_Generic(&r->slots[1][1], U *%s *:1, default:0), "slot");`, q), true},
			{fmt.Sprintf(`_Static_assert(_Generic(&r->deep[0], U **%s *:1, default:0), "deep");`, q), true},
		} {
			t.Run(q+"/"+tc.body, func(t *testing.T) {
				src := common + "void main(void){" + q + " Row *r=&frame.rows[1];" + tc.body + "}"
				checkQualifiedSource(t, src, tc.ok)
			})
		}
	}
}

func checkQualifiedSource(t *testing.T, src string, ok bool) {
	t.Helper()
	if _, err := Parse([]byte(src)); (err == nil) != ok {
		t.Errorf("djnz51 acceptance, want %t, error %v\n%s", ok, err, src)
	}
	if os.Getenv("DJNZ51_TEST_CLANG") == "1" {
		cmd := exec.Command("clang", "-ffreestanding", "-std=c11", "-pedantic-errors", "-Werror", "-fsyntax-only", "-x", "c", "-")
		cmd.Stdin = strings.NewReader(src)
		if out, err := cmd.CombinedOutput(); (err == nil) != ok {
			t.Errorf("clang acceptance, want %t, error %v\n%s", ok, err, out)
		}
	}
}

func TestConditionalPointerQualifiers(t *testing.T) {
	for _, base := range []string{"unsigned char", "struct N"} {
		for _, tc := range []struct {
			a, b, result string
			ok           bool
		}{
			{"T **", "T *volatile *", "T *volatile *", true},
			{"T *const *", "T *volatile *", "T *const volatile *", true},
			{"T *const *", "T *volatile *", "T *const *", false},
			{"T **", "const T **", "const T **", false},
			{"T **", "volatile T **", "volatile T **", false},
			{"T ***", "T *const **", "T *const **", false},
			{"T ***", "T **const volatile *", "T **const volatile *", true},
			{"const T **", "const T *volatile *", "const T *volatile *", true},
		} {
			for _, choice := range []string{"a:b", "b:a"} {
				src := fmt.Sprintf(`
    struct N { int x; }; typedef %s T;
    typedef %s Result;
    struct Pair { %s a; %s b; } pair;
    void main(void) {
      %s a = pair.a; %s b = pair.b;
      Result r = pair.a ? %s;
      _Static_assert(_Generic(pair.a ? %s, Result:1, default:0), "composite");
    }`, base, tc.result, tc.a, tc.b, tc.a, tc.b, choice, choice)
				checkQualifiedSource(t, src, tc.ok)
			}
		}
	}
}

func TestQualifiedRowFields(t *testing.T) {
	for _, slot := range []struct {
		typ      string
		writable bool
	}{
		{"U *volatile", true}, {"U *const", false}, {"const volatile U *", true},
		{"volatile U *const", false}, {"struct N *const volatile", false},
	} {
		defs := fmt.Sprintf(`
   typedef unsigned char U;
   struct N { int x; };
   typedef %s Slot;
   struct View { Slot (*rows)[2]; } v;
   Slot a[3][2];
  `, slot.typ)
		for _, tc := range []struct {
			body string
			ok   bool
		}{
			{"v.rows = a;", true},
			{"Slot *p = &v.rows[1][1];", true},
			{"Slot (*p)[2] = v.rows;", true},
			{"v.rows[1][1] = 0;", slot.writable},
			{"U **p = &v.rows[1][1];", false},
			{"U *(*p)[2] = v.rows;", false},
			{`_Static_assert(_Generic(&v.rows[1][1], Slot *:1, default:0), "element");`, true},
		} {
			checkQualifiedSource(t, defs+"void main(void){"+tc.body+"}", tc.ok)
		}
	}
}
