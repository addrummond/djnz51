package ir

import "testing"

func TestRecordPointerSlots(t *testing.T) {
	const defs = `
		struct N { int x; struct N *next; };
		typedef struct N N;
		struct Q { N *first, **tail; N **slots[2]; N ***deep; };
		N a, b, *head;
		struct Q q = {0, &q.first, {&head, &head}, &q.slots[1]};
	`
	mustParseIR(t, defs+`
		void set(N **dst, N *src){ *dst = src; }
		int walk(const N *p){ p = p->next; return p->x; }
		void main(void) {
			_Static_assert(_Generic(q.tail, N **:1, default:0), "depth");
			_Static_assert(_Generic(*q.slots[0], N *:1, default:0), "array");
			_Static_assert(sizeof **q.deep == sizeof(N *), "slot");
			N **p = q.tail;
			set(p,&a); set(*q.deep,&b);
			struct Q local = {0, &head};
			set(local.tail, q.first);
			walk(&a);
		}
	`)
	for _, body := range []string{
		"q.tail = &a;", "q.tail = &q.tail;", "q.tail->x = 1;",
		"q.tail = &q.slots[0];", "N *p=q.tail;", "N **p=head;",
		"struct Other { int x; }; struct Other *o; q.tail=&o;",
		"N *const fixed=&a; q.tail=&fixed;",
		"const N **bad = q.tail;", "struct Q local={0, &a};",
	} {
		if _, err := Parse([]byte(defs + "void main(void){" + body + "}")); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestPointerMemberQualifiers(t *testing.T) {
	const defs = `
		struct S {int x;};
		struct View { struct S *const *slot; const struct S **read; };
		struct S a, *p;
		struct View v;
	`
	mustParseIR(t, defs+`void main(void){v.slot=&p; (*v.slot)->x=1; *v.read=&a;}`)
	for _, fn := range []string{
		"void f(void){*v.slot=&a;}",
		"void f(void){(*v.read)->x=1;}",
		"void f(struct S *const p){p=&a;}",
		"void f(struct S **p){p->x=1;}",
		"void f(struct S **p){} void g(void){f(&a);}",
	} {
		if _, err := Parse([]byte(defs + fn + "void main(void){}")); err == nil {
			t.Errorf("accepted %s", fn)
		}
	}
}

func TestRecordPointerFieldsAcrossUnits(t *testing.T) {
	const header = `
	struct Node {int x;};
	struct View {struct Node *volatile *slot; int *const (*rows)[2];};
	`
	const caller = header + `
	extern int inspect(struct View *);
	struct View view;
	void main(void){inspect(&view);}
	`
	for _, tc := range []struct {
		field string
		ok    bool
	}{
		{"struct Node *volatile *slot; int *const (*rows)[2];", true},
		{"struct Node **slot; int *const (*rows)[2];", false},
		{"struct Node *volatile *slot; int *(*rows)[2];", false},
		{"struct Node *volatile *slot; int *const (*rows)[3];", false},
	} {
		callee := "struct Node {int x;}; struct View {" + tc.field + "}; int inspect(struct View *v){ return v->slot != 0; }"
		if _, err := ParseUnits(pair(caller, callee)); (err == nil) != tc.ok {
			t.Errorf("%s: want accepted=%t, got %v", tc.field, tc.ok, err)
		}
	}
}
