package parse

import (
	"strings"
	"testing"
)

func unit(t *testing.T, src string) *Unit {
	t.Helper()
	u, err := Parse(src, "test.c")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestUnit(t *testing.T) {
	u := unit(t, `
 typedef unsigned char Byte;
 struct S { Byte flags:3; int (*cb)(int); };
 static int run(int n, Byte (*rows)[n], int (*cb)(int)) {
   int data[n++];
   struct S s = { .flags = 1, .cb = cb };
   for (int i=0; i<n; ++i) data[i] = s.cb(rows[0][i]);
   return _Generic(data[0], int: data[0], default: -1);
 }`)
	if len(u.Declarations) != 3 || !u.Declarations[0].Typedef {
		t.Fatal("declarations")
	}
	fields := u.Declarations[1].Operand().Members
	if fields[0].Declarators[0].Width.At.Text != "3" {
		t.Fatal("field width")
	}
	fn := u.Declarations[2]
	params := fn.Declarators[0].Ops[0].Params
	row := params[1].Declarators[0]
	if row.Ops[0].At.Text != "*" || row.Ops[1].Bound.At.Text != "n" {
		t.Fatal("pointer to row")
	}
	cb := params[2].Declarators[0]
	if cb.Ops[0].At.Text != "*" || len(cb.Ops[1].Params) != 1 {
		t.Fatal("callback")
	}
	items := fn.Body.Items
	if items[0].Value.Decl.Declarators[0].Ops[0].Bound.Kind != ExprPostfix {
		t.Fatal("VLA")
	}
	init := items[1].Value.Decl.Declarators[0].Init
	if init.Items[1].Path[0].At.Text != "cb" || init.Items[1].Value.Expr.At.Text != "cb" {
		t.Fatal("initializer")
	}
	loop := items[2]
	if loop.Init.Decl.Declarators[0].Name.Text != "i" || loop.Step.Expr.Kind != ExprPrefix || loop.Body.Value.Expr.Right.Kind != ExprCall {
		t.Fatal("loop")
	}
	if len(items[3].Value.Expr.Arms) != 2 {
		t.Fatal("generic selection")
	}
}

func TestTypedefScopes(t *testing.T) {
	u := unit(t, `
 typedef int T;
 int f(int x) {
  { int T = 2; (T) * x; }
  for(int T=0;T<x;T++) (T) * x;
  return (T) * &x;
 }
 int g(int T, int x){return (T) * x;}`)
	body := u.Declarations[1].Body.Items
	for _, x := range []*Expr{body[0].Items[1].Value.Expr, body[1].Body.Value.Expr, u.Declarations[2].Body.Items[0].Value.Expr} {
		if x.Kind != ExprBinary || x.At.Text != "*" {
			t.Fatal("shadowed typedef parsed as cast")
		}
	}
	if body[2].Value.Expr.Kind != ExprCast {
		t.Fatal("outer typedef lost")
	}
}

func TestParseErrors(t *testing.T) {
	for _, src := range []string{"int f(){return 1 + ;}", "int x = { [1] 3 };", "int f(){int a[1+];}", "int (*p)(int;", "int f(){", "int x; /*", "int " + strings.Repeat("*", 600) + "p;"} {
		if _, err := Parse(src, "example.c"); err == nil || !strings.Contains(err.Error(), "example.c:1:") {
			t.Errorf("%q: %v", src, err)
		}
	}
}

func FuzzUnit(f *testing.F) {
	for _, src := range []string{"int x;", "int f(int n){return n+1;}", "struct S { int (*f)(int); };", "typedef int T; T x[2] = { [1]=1 };"} {
		f.Add(src)
	}
	f.Fuzz(func(t *testing.T, src string) { Parse(src, "fuzz.c") })
}

func TestTypeNames(t *testing.T) {
	u := unit(t, `
 typedef int T;
 _Alignas(T) _Atomic(T *) counter;
 int f(int n) {
   T (*p)[n] = (T (*)[n])0;
   return sizeof(T (*)[n]) + _Generic(p, T (*)[n]: 3, default: 2);
 }`)
	v := u.Declarations[1]
	if v.Alignments[0].Type.Operand().Alias.Text != "T" || v.Operand().Atomic.Abstract.Ops[0].At.Text != "*" {
		t.Fatal("alignment or atomic operand")
	}
	items := u.Declarations[2].Body.Items
	sum := items[1].Value.Expr
	for _, n := range []*TypeName{items[0].Value.Decl.Declarators[0].Init.Expr.TypeName, sum.Left.TypeName, sum.Right.Arms[0].TypeName} {
		if n.Operand().Alias.Text != "T" || n.Abstract.Ops[0].At.Text != "*" || n.Abstract.Ops[1].Bound.At.Text != "n" {
			t.Fatal("incorrect pointer-to-row type")
		}
	}
}

func TestC23Syntax(t *testing.T) {
	u := unit(t, `enum E : unsigned char { X=3, Y };
 unsigned _BitInt(24) a;
 typeof(a + 1) b;
 typeof_unqual(int (*)(int)) cb;`)
	if u.Declarations[0].Operand().Underlying.Keywords[1].Text != "char" || u.Declarations[1].Operand().BitWidth.At.Text != "24" || u.Declarations[2].Operand().Typeof.Expr.At.Text != "+" || len(u.Declarations[3].Operand().Typeof.Type.Abstract.Ops) != 2 {
		t.Fatal("incomplete type")
	}
}

func TestMalformedOperands(t *testing.T) {
	for _, src := range []string{
		"int f(void){return (int +) 3;}",
		"int f(void){return sizeof(int +);}",
		"_Atomic(int +) x;",
		"int f(void){return _Generic(x, int +: 0);}",
		"int f(void){return 1.2.3;}",
		"_Alignas(1 +) int x;",
		"int f(void){return __djnz51_va_arg(ap, int * +);}",
		"enum E{a=1+,b};",
	} {
		if _, err := Parse(src, "bad.c"); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
}

func TestNestedAbstractDeclarators(t *testing.T) {
	u := unit(t, `
 typedef int T;
 int (*(*factory(int n, int a[static restrict 4]))[3])(T);
 int compare(int (T), int (*)[2], int (*const *) (int, ...));
 int f(void){return sizeof(int (*(*)(T))[4]);}
 `)
	check := func(d *Declarator, want string) {
		t.Helper()
		var got string
		for _, op := range d.Ops {
			got += op.At.Text
		}
		if got != want {
			t.Errorf("operators for %q = %q, want %q", d.Name.Text, got, want)
		}
	}
	f := u.Declarations[1].Declarators[0]
	check(f.Declarator, "(*[*(")
	a := f.Ops[0].Params[1].Declarators[0].Ops[0]
	if !a.Static || a.Qualifiers[0].Text != "restrict" || a.Bound.At.Text != "4" {
		t.Fatal(a)
	}
	params := u.Declarations[2].Declarators[0].Ops[0].Params
	check(params[0].Declarators[0].Declarator, "(")
	check(params[1].Declarators[0].Declarator, "*[")
	check(params[2].Declarators[0].Declarator, "**(")
	check(u.Declarations[3].Body.Items[0].Value.Expr.TypeName.Abstract, "*(*[")
}

func TestAttributesAndCompoundLiterals(t *testing.T) {
	u := unit(t, `
 [[vendor::metadata({key: [a,b]}, x)]] int x [[maybe_unused]];
 int f(void){
 auto v = (static int[2]){1,2}[0];
 [[vendor::label]] first:
 switch(v){case 0: [[fallthrough]];default:break;}
 return sizeof (struct {int a;}){.a=0}.a + 0xAB'CD;
 }
 `)
	d := u.Declarations[0]
	if d.Attributes[0].Tokens[0].Children[2].End.Text != "]" || d.Declarators[0].Attributes[0].Name.Text != "maybe_unused" {
		t.Fatal("attribute tree")
	}
	items := u.Declarations[1].Body.Items
	auto := items[0].Value.Decl
	if !auto.Inferred || auto.Declarators[0].Init.Expr.Left.Storage[0].Text != "static" {
		t.Fatal("compound literal")
	}
	if items[1].Attributes[0].Name.Text != "label" || items[2].Body.Items[1].Attributes[0].Name.Text != "fallthrough" {
		t.Fatal("statement attribute")
	}
	sum := items[3].Value.Expr
	if sum.Left.Left.Kind != ExprMember || sum.Right.At.Text != "0xABCD" {
		t.Fatal("sizeof compound literal")
	}
}

func TestExpressionProductions(t *testing.T) {
	body := unit(t, `int f(void){a=b=c?d,e:f?g:h; return (a+b)*c/d-e<<f==g&&h||i;}`).Declarations[0].Body
	a := body.Items[0].Value.Expr
	if a.Kind != ExprAssign || a.Right.Kind != ExprAssign || a.Right.Right.Middle.Kind != ExprComma || a.Right.Right.Right.Kind != ExprSelect {
		t.Fatal("assignment or conditional association")
	}
	x := body.Items[1].Value.Expr
	for _, op := range []string{"||", "&&", "==", "<<", "-", "/", "*", "+"} {
		if x.At.Text != op {
			t.Fatalf("got %q, want %q", x.At.Text, op)
		}
		x = x.Left
	}
}

func TestGrammarConstraints(t *testing.T) {
	for _, src := range []string{
		"int f(){if(1) int x;}",
		"int f(){a+b=c;}",
		"int f(){x?y:z=1;}",
		"int f(){++(int)x;}",
		"int f(){return (static int)x;}",
		"int f(int a[static]);",
		"[[v::x((a])]] int x;",
		"int x {}",
		"int f(static_assert(1););",
		"struct S {extern int x;};",
	} {
		if _, err := Parse(src, "bad.c"); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

func TestDeclaratorBinding(t *testing.T) {
	// Read each declaration as an expression operating on the name.
	for _, tc := range []struct{ src, ops string }{
		{"int *a[3];", "[*"},
		{"int (*a)[3];", "*["},
		{"int *a(void);", "(*"},
		{"int (*a)(void);", "*("},
		{"int (*(*a[2])(int))[3];", "[*(*["},
	} {
		d := unit(t, tc.src).Declarations[0].Declarators[0]
		got := ""
		for _, op := range d.Ops {
			got += op.At.Text
		}
		if got != tc.ops {
			t.Errorf("%s gives %q, want %q", tc.src, got, tc.ops)
		}
	}
}

func TestEnumTypeAndBitField(t *testing.T) {
	u := unit(t, `
 typedef unsigned long Code;
 enum E : Code;
 enum E : Code { A=1, B };
 struct Flags { enum E : 3; enum E value : 5; };
 `)
	if u.Declarations[1].Operand().Underlying.Operand().Alias.Text != "Code" || !u.Declarations[2].Operand().Defined {
		t.Fatal("fixed underlying type")
	}
	field := u.Declarations[3].Operand().Members[0]
	if field.Operand().Underlying != nil || field.Declarators[0].Width.At.Text != "3" {
		t.Fatal("unnamed enum bit-field")
	}
}

func TestTypeofOperands(t *testing.T) {
	u := unit(t, "int n; typeof(n++) x; typeof_unqual(int (*)[3]) p;")
	expr, typ := u.Declarations[1].Operand().Typeof, u.Declarations[2].Operand().Typeof
	if expr.Expr.Kind != ExprPostfix || expr.Type != nil || typ.Expr != nil || typ.At.Text != "typeof_unqual" || len(typ.Type.Abstract.Ops) != 2 {
		t.Fatal("typeof operand or operator lost")
	}
	seq := unit(t, "typeof(int) typeof(char) x;").Declarations[0].Sequence
	if len(seq) != 2 || seq[0].Operand.Typeof.Type.Keywords[0].Text != "int" || seq[1].Operand.Typeof.Type.Keywords[0].Text != "char" {
		t.Fatal("multiple typeof specifiers")
	}
}

func TestStatementHotAttributes(t *testing.T) {
	u := unit(t, `void main(void){
 [[djnz51::hot]] while (x) ;
 [[djnz51::hot(3)]] for (;;) break;
 [[djnz51::hot(2,16)]] do {} while(x);
 [[djnz51::hot(2,8+8)]] {x++;}
 }`)
	for j, s := range u.Declarations[0].Body.Items {
		if len(s.Attributes) != 1 || s.Attributes[0].Namespace.Text != "djnz51" || s.Attributes[0].Name.Text != "hot" || len(s.Attributes[0].Args) != min(j, 2) {
			t.Fatal(s)
		}
	}
}

func TestGenericAssociationDeclarators(t *testing.T) {
	u := unit(t, `int f(int x){return _Generic(x,int[2][3]:0,int (*const *)(int):1,default:x);}`)
	arms := u.Declarations[0].Body.Items[0].Value.Expr.Arms
	for j, want := range []string{"[[", "**("} {
		var got string
		for _, op := range arms[j].TypeName.Abstract.Ops {
			got += op.At.Text
		}
		if got != want {
			t.Errorf("arm %d: %s", j, got)
		}
	}
}

func TestGrammaticalRoles(t *testing.T) {
	u := unit(t, `_Atomic(int) _Atomic(char) a;
 int (*callbacks[2])(void);
 void f(void){goto done; s.member=1; done:;}`)
	seq := u.Declarations[0].Sequence
	if len(seq) != 2 || seq[0].Operand.Atomic.Keywords[0].Text != "int" || seq[1].Operand.Atomic.Keywords[0].Text != "char" {
		t.Fatal("lost atomic operand")
	}
	ops := u.Declarations[1].Declarators[0].Ops
	if len(ops) != 3 || ops[0].Kind != ArrayOp || ops[1].Kind != PointerOp || ops[2].Kind != FunctionOp {
		t.Fatal(ops)
	}
	items := u.Declarations[2].Body.Items
	if items[0].Target.Text != "done" || items[1].Value.Expr.Left.Member.Text != "member" {
		t.Fatal("lost name")
	}
	var names []string
	types := 0
	Inspect(u, func(n Node) bool {
		if _, ok := n.(*TypeName); ok {
			types++
		}
		if e, ok := n.(*Expr); ok && e.Kind == ExprName {
			names = append(names, e.At.Text)
		}
		return true
	})
	if types != 2 || strings.Join(names, ",") != "s" {
		t.Fatalf("types %d, names %v", types, names)
	}
}

func TestBlockPrototypeAndObject(t *testing.T) {
	u := unit(t, `void f(void) { int g(char *), n = 2; }`)
	decl := u.Declarations[0].Body.Items[0].Value.Decl
	if len(decl.Declarators) != 2 || len(decl.Storage) != 0 {
		t.Fatal("mixed block declaration")
	}
	fn, obj := decl.Declarators[0], decl.Declarators[1]
	if fn.Ops[0].Kind != FunctionOp || len(fn.Ops[0].Params) != 1 || obj.Init.Expr.At.Text != "2" {
		t.Fatal("function and object declarators")
	}
}

func TestSelectionTypedefScope(t *testing.T) {
	u := unit(t, `
 typedef int T;
 int f(int x) {
    if (sizeof(enum { T=3 })) (T) * x; else (T) * x;
    return (T) * &x;
 }`)
	body := u.Declarations[1].Body.Items
	if body[0].Body.Value.Expr.Kind != ExprBinary || body[0].Otherwise.Value.Expr.Kind != ExprBinary || body[1].Value.Expr.Kind != ExprCast {
		t.Fatal("the enumerator should hide the typedef only within the if statement")
	}
}

func TestIdentifierList(t *testing.T) {
	d := unit(t, "int sum(a,b,c) int c; register char b,a; {return a+b+c;}").Declarations[0]
	op := d.Declarators[0].Ops[0]
	if len(op.Identifiers) != 3 || op.Identifiers[0].Text != "a" || len(op.Params) != 2 || len(op.Params[1].Declarators) != 2 || d.Body == nil {
		t.Fatalf("unexpected definition: %+v", op)
	}
}

func TestStdioAttributes(t *testing.T) {
	u := unit(t, `
    [[djnz51::putchar]] static int tx(int ch){return ch;}
    [[djnz51::getchar]] int rx(void){return 0;}`)
	for j, name := range []string{"putchar", "getchar"} {
		d := u.Declarations[j]
		if d.Body == nil || len(d.Attributes) != 1 || d.Attributes[0].Namespace.Text != "djnz51" || d.Attributes[0].Name.Text != name || d.Attributes[0].Parenthesized {
			t.Fatal(d)
		}
	}
}

func TestSplicedTokenPositions(t *testing.T) {
	tokens := Lex("in\\\nt x=\\\r\n42;\n", "test.c", func(at Token, msg string) { t.Fatal(at, msg) })
	for i, want := range []Token{{"int", "test.c", 1, 1, "test.c"}, {"x", "test.c", 2, 3, "test.c"}, {"=", "test.c", 2, 4, "test.c"}, {"42", "test.c", 3, 1, "test.c"}, {";", "test.c", 3, 3, "test.c"}, {"", "test.c", 4, 1, "test.c"}} {
		if tokens[i] != want {
			t.Fatalf("token %d: got %+v, want %+v", i, tokens[i], want)
		}
	}
}

func TestConstexprStorage(t *testing.T) {
	u := unit(t, "static constexpr int a=1;")
	d := u.Declarations[0]
	if len(d.Storage) != 2 || d.Storage[1].Text != "constexpr" || len(d.Declarators) != 1 {
		t.Fatal("missing constexpr declaration")
	}
}

func TestConstevalAssert(t *testing.T) {
	u := unit(t, `void f(int x) {
        __djnz51_consteval_assert(x);
        __djnz51_consteval_assert((x, 1), "pin " "range");
    }`)
	items := u.Declarations[0].Body.Items
	if items[0].Kind != StmtRequire || items[0].AssertionMessage != nil ||
		items[1].Kind != StmtRequire || len(items[1].AssertionMessage) != 2 {
		t.Fatalf("unexpected assertions: %+v %+v", items[0], items[1])
	}
}

func TestMetadataStatement(t *testing.T) {
	u := unit(t, `void f(int i){__djnz51_metadata("a" ".v1",0,i+1,"count",i);}`)
	s := u.Declarations[0].Body.Items[0]
	if s.Kind != StmtMetadata || s.Metadata == nil || len(s.Metadata.Schema) != 2 || len(s.Metadata.Field) != 1 || s.Metadata.Values[1] == nil {
		t.Fatalf("%+v", s)
	}
}

func TestXDataAddressAndAlignment(t *testing.T) {
	d := unit(t, `[[djnz51::xdata_at(0x100 + 2)]] alignas(2) unsigned char a[8];`).Declarations[0]
	if len(d.Attributes) != 1 || d.Attributes[0].Name.Text != "xdata_at" || len(d.Attributes[0].Args) != 1 || len(d.Alignments) != 1 {
		t.Fatal(d)
	}
}

func TestInlineDefinitionTokens(t *testing.T) {
	u := unit(t, `inline int a=1'000, b=(2);
 inline int f(int n) { /* ignore */ return (n) + sizeof u8"x"; }`)
	for i, item := range []InitDeclarator{u.Declarations[0].Declarators[0], u.Declarations[0].Declarators[1], u.Declarations[1].Declarators[0]} {
		want := []string{"inline int a = 1'000", "inline int b = ( 2 )", `inline int f ( int n ) { return ( n ) + sizeof u8"x" ; }`}[i]
		if got := strings.Join(item.InlineTokens, " "); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestLiteralPrefixes(t *testing.T) {
	u := unit(t, `int a=U'京'; unsigned b[]=L"京" "!" L"\0"; unsigned c=u'x';`)
	a := u.Declarations[0].Declarators[0].Init.Expr
	if a.Kind != ExprLiteral || a.At.Text != "U'京'" || a.At.Identifier() {
		t.Fatal(a)
	}
	b := u.Declarations[1].Declarators[0].Init.Expr
	if b.Kind != ExprString || len(b.Strings) != 3 || b.Strings[0].Text != `L"京"` || b.Strings[2].Text != `L"\0"` {
		t.Fatal(b)
	}
	c := u.Declarations[2].Declarators[0].Init.Expr
	if c.Kind != ExprLiteral || c.At.Text != "u'x'" {
		t.Fatal(c)
	}
}

func TestParameterEnumeratorHidesTypedef(t *testing.T) {
	u := unit(t, `
 typedef unsigned char E;
 int f(int a[sizeof(enum {E=3})]) {
    return (E) * 2;
 }
 E x;
 int g(int (*p)(int a[sizeof(enum {E=4})])){ E y=5; return y; }
 `)
	if x := u.Declarations[1].Body.Items[0].Value.Expr; x.Kind != ExprBinary || x.At.Text != "*" {
		t.Fatal("parameter enumerator parsed as a cast")
	}
}
