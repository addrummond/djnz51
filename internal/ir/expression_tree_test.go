package ir

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/parse"
)

func syntaxOnly(t *testing.T, src string) *parse.Expr {
	t.Helper()
	var errors diagnostics
	r := parse.Parser{Tokens: errors.lex(src, "test.c")}
	x := r.Expression(parse.CommaBP)
	if x == nil || r.Peek().Text != "" || len(errors) != 0 {
		t.Fatalf("reading %q: %v at %v", src, errors, r.Peek())
	}
	return x
}

func TestLiteralConstantWidth(t *testing.T) {
	var p frontend
	for _, tc := range []struct {
		typ  Type
		want uint64
	}{
		{Sbyte, 0xff}, {Int, 0xffff}, {Int24, 0xffffff},
		{Ulong, 0xffffffff}, {LongLong, 0xffffffffffffffff},
	} {
		x := checkedExpr{kind: exLiteral, typ: tc.typ, bits: ^uint64(0)}
		if got, typ := p.constantTreeValue(&x); got != tc.want || typ != tc.typ {
			t.Errorf("type %v: got %#x (%v), want %#x", tc.typ, got, typ, tc.want)
		}
	}
}

func TestPointerUpdateTrees(t *testing.T) {
	var want []Inst
	for _, src := range []string{"*p++", "*(p++)", "*(p)++", "*((p)++)", "*(((p)))++"} {
		x := syntaxOnly(t, src)
		if x.Kind != parse.ExprPrefix || x.At.Text != "*" || x.Left.Kind != parse.ExprPostfix || x.Left.Left.At.Text != "p" {
			t.Fatalf("wrong binding for %s", src)
		}
		p := frontend{decls: map[string]declaration{"p": {ctype: (&sourceType{scalar: Int}).pointer(), name: "p", typ: Uint, stored: mutablePointer, pointee: Int}}}
		y := p.checkExpression(x, 0)
		if y == nil || !y.modifiable || y.typ != Int || y.left.addressable() {
			t.Fatalf("wrong value category for %s", src)
		}
		// No source token stream or symbol table during lowering.
		p.decls = nil
		q := p.evaluator()
		q.lowerExpression(y)
		if want == nil {
			want = q.fn.Code
		}
		if !reflect.DeepEqual(want, q.fn.Code) {
			t.Fatalf("%s: %v, want %v", src, q.fn.Code, want)
		}
	}
	x := syntaxOnly(t, "(*(p))++")
	if x.Kind != parse.ExprPostfix || x.Left.Kind != parse.ExprPrefix || x.Left.At.Text != "*" {
		t.Fatal("update must apply to the pointed-to object")
	}
}

func TestExpressionAssociativity(t *testing.T) {
	x := syntaxOnly(t, "a = b = x - y - z ? f(i, j), k : m ? n : o")
	if x.Kind != parse.ExprAssign || x.Right.Kind != parse.ExprAssign {
		t.Fatal("assignment")
	}
	s := x.Right.Right
	if s.Kind != parse.ExprSelect || s.Right.Kind != parse.ExprSelect || s.Left.Left.At.Text != "-" || s.Middle.Kind != parse.ExprComma || len(s.Middle.Left.Args) != 2 {
		t.Fatal("conditional binding")
	}
}

func TestCheckedFunctionScopes(t *testing.T) {
	var errors diagnostics
	ts := errors.lex("{ int a=3; int *p=&a; for(int i=0;i<3;i++) { int i=*p; if(i) continue; a+=i; } return a; }", "test.c")
	before := slices.Clone(ts)
	p := frontend{phaseContext: phaseContext{errors: &errors, signature: declaration{parameterInfo: &parameterInfo{}, name: "f", typ: Int}}}
	r := parse.Parser{Tokens: ts}
	n := r.Statement(true)
	if r.Message != "" {
		t.Fatal(r.Message)
	}
	body := p.checkBody(n)
	if len(errors) > 0 || !slices.Equal(ts, before) || len(p.scopes) != 0 {
		t.Fatal("checking mutated source or leaked a scope", errors)
	}
	loop := body.items[2]
	inner := loop.body.items
	for _, v := range []checkedAction{body.items[0].action, body.items[1].action, loop.action, loop.step, inner[0].action, inner[2].action, body.items[3].action} {
		if v.checked == nil && (len(v.locals) != 1 || len(v.locals[0].writes) != 1 || v.locals[0].writes[0].checked == nil) {
			t.Fatal("unchecked clause")
		}
	}
	if loop.test.left.place.name != loop.step.checked.left.place.name || loop.step.checked.left.place.name == inner[1].test.place.name {
		t.Fatal("loop step captured the inner declaration")
	}
	q := p.evaluator()
	q.fn.Name = "f"
	q.fn.Ret = Int
	q.lowerStatement(body)
	if len(errors) != 0 || len(q.fn.Code) == 0 {
		t.Fatal("failed to lower checked function", errors)
	}
}

func TestScopeAfterSpecializedDeclaration(t *testing.T) {
	p := mustParseIR(t, `
		volatile int result;
		int *choose(int flag, int *a, int *b) { return flag ? a : b; }
		void main(void) {
			int n = 1, total = 0;
			typedef int element;
			element a[3] = { 2, 4, 8 };
			element *p = choose(n, a, a+1);
			for (int i=0, end=3; i < end; i += (n ? 1 : 2)) {
				int i = *(p)++;
				if (i == 4) continue;
				total += i;
			}
			result = total;
		}
	`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 10 {
		t.Fatalf("result = %d, want 10", m.mem["result"])
	}
}

func TestCheckedPointerConditional(t *testing.T) {
	p := frontend{decls: map[string]declaration{
		"i": {name: "i", typ: Int},
		"p": {ctype: (&sourceType{scalar: Int}).pointer(), name: "p", typ: Uint, pointee: Int, stored: mutablePointer},
		"q": {ctype: (&sourceType{scalar: Int, qualifiers: constPointer}).pointer(), name: "q", typ: Uint, pointee: Int, stored: constPointer},
	}}
	for _, src := range []string{"*(i ? p : q)", "*(i ? q : 0)", "*(i ? 0 : q)"} {
		x := p.checkExpression(syntaxOnly(t, src), 0)
		if x == nil || x.typ != Int || x.modifiable || !x.addressable() {
			t.Fatalf("lost const in %s", src)
		}
	}
}

func TestCheckedInitializerBoundsAndSelection(t *testing.T) {
	var errors diagnostics
	ts := errors.lex(`{
        int n=2;
        int a[n++][2];
        int b[3] = { [_Generic(n++, int: 2, default: 0)] = n };
        int (*op)(int) = &inc;
        a[0][1]=b[2];
        return _Generic(n++, int: op(a[0][1]), default: n++);
    }`, "test.c")
	p := frontend{phaseContext: phaseContext{errors: &errors, signature: declaration{parameterInfo: &parameterInfo{}, name: "f", typ: Int}},
		module: newModule(MemoryModel{}, nil), decls: map[string]declaration{"inc": {name: "inc", typ: Int, function: true, params: []Type{Int}, parameterInfo: &parameterInfo{}}},
	}
	inc := p.decls["inc"]
	inc.formals[0] = &formalType{lvalue: lvalue{ctype: &sourceType{scalar: Int}}}
	inc.ctype = inc.functionType(&sourceType{scalar: Int})
	p.decls["inc"] = inc
	r := parse.Parser{Tokens: ts}
	n := r.Statement(true)
	if r.Message != "" {
		t.Fatal(r.Message)
	}
	body := p.checkBody(n)
	for k, item := range body.items {
		v := item.action
		if k < 4 && len(v.locals) != 1 || k >= 4 && v.checked == nil {
			t.Fatalf("unchecked statement %d", k)
		}
	}
	a := body.items[1].action.locals[0]
	if len(a.effects) == 0 || a.effects[0].shape.bounds[0].value.kind != exPostUpdate {
		t.Fatal("missing bound")
	}
	b := body.items[2].action.locals[0]
	if len(b.writes) != 3 || b.writes[0].index != 2 || b.writes[0].checked == nil {
		t.Fatal("missing designated write")
	}
	if p.module != nil && len(p.module.selectors)+len(p.module.targets) != 0 {
		t.Fatal("checking changed program")
	}
	q := p.evaluator()
	q.fn.Name = "f"
	q.fn.Ret = Int
	q.lowerStatement(body)
	if len(errors) != 0 || q.callbacks.ids["inc"] == 0 || len(q.fn.Code) == 0 {
		t.Fatal("lowering", errors)
	}
}

func TestBoundAndGenericSideEffects(t *testing.T) {
	m := newMachine(mustParseIR(t, `
        int result;
        int inc(int n){return n+1;}
        void main(void){
            int n=2;
            int a[n++][2];
            int b[3]={[_Generic(n++,int:2,default:0)]=n};
            int (*op)(int)=inc;
            a[0][1]=b[2];
            int y=_Generic(n++,int:op(a[0][1]),default:n++);
            int z=sizeof(int[n++]);
            result=1000*n+100*y+10*z+sizeof a;
        }`))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 4468 {
		t.Fatal(m.mem, err)
	}
}

func TestSelectedCallbackSlotAddress(t *testing.T) {
	m := newMachine(mustParseIR(t, `
        typedef int (*Op)(int);
        int inc(int n){return n+1;}
        int dec(int n){return n-1;}
        Op table[2]={inc,dec};
        int result;
        int run(Op *p,int n){return (*p)(n);}
        void main(void){
            int i=1;
            Op *p=_Generic(i++, int:&table[i++],default:&table[0]);
            result=run(p,7)+10*i;
        }`))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 26 {
		t.Fatal(m.mem, err)
	}
}

func TestCheckedPointerConstraints(t *testing.T) {
	for _, src := range []string{
		`void f(char **p){} void main(void){f("abc");}`,
		`void f(char (*p)[4]){} void main(void){f("abc");}`,
		`void f(char *p){} void main(void){f(&"abc");}`,
		`void f(char **p){} void main(void){f(_Generic(1,int:"abc"));}`,
		`void main(void){register int x; int *p=&_Generic(1,int:x);}`,
		`typedef struct{int n;} S; void main(void){register S s;int *p=&s.n;}`,
		`typedef struct{int n;} S; S get(void){S s={1};return s;}void main(void){const int *p=&get().n;}`,
		`typedef struct{int n;} S; void main(void){S s={1};const int *p=&(0,s).n;}`,
		`typedef struct{int n;} S; void main(void){S s={1};const S *p=&_Generic(1,int:(0,s));}`,
	} {
		if _, err := Parse([]byte(src)); err == nil || strings.Contains(err.Error(), "invalid IR") {
			t.Errorf("%s: expected a source diagnostic, got %v", src, err)
		}
	}
}

// Inspect the checked location before lowering. Equivalent spellings must
// retain the same qualifiers and leave the increment on a single index.
func TestCheckedIndexIdentity(t *testing.T) {
	for _, form := range []string{"a[i++]", "(i++)[a]", "*(&a[i++])", "_Generic(i,int:a[i++])"} {
		t.Run(form, func(t *testing.T) {
			p := frontend{decls: map[string]declaration{
				"a": {name: "a", typ: Int, length: 3, volatile: true},
				"i": {name: "i", typ: Int},
			}}
			x := p.checkExpression(syntaxOnly(t, form), 0)
			if x == nil || x.kind != exIndex || !x.addressable() || !x.modifiable || !x.ctype.qualifiers.volatile() || x.left.array.name != "a" || x.right.kind != exPostUpdate {
				t.Fatalf("unexpected checked location for %s: %+v", form, x)
			}
			p.decls = nil
			addr := p.locationAddress(x, x.at)
			if addr == nil || !addr.pointer.stored.volatile() || addr.left != x || addr.ctype.element != x.ctype {
				t.Fatalf("lost location taking the address of %s", form)
			}
		})
	}
}

func TestCheckedStringPointerConversions(t *testing.T) {
	mustParseIR(t, `
	unsigned char *get(void){return "abc";}
	int read(const unsigned char *p){return p[1];}
	int row(char (*p)[4]){return (*p)[1];}
	int result;
	void main(void){
		unsigned char *p="abc";
		result=read(p)+read(_Generic(1,int:"abc"))+row(&"abc");
		p="def";
		result+=read(p)+read(get());
	}`)
}
