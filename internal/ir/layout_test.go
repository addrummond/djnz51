package ir

import "testing"

func TestInvalidLayoutQueries(t *testing.T) {
	for _, decl := range []string{
		"_Alignas(2) int a;", "_Alignas(-1) int a;", "_Alignas(void) int a;",
		"int x; _Alignas(x) int a;", "_Alignas(1) void f(void);",
		"struct Bad { _Alignas(4) int n; };", "void f(void){ register int _Alignas(1) n; }",
		"void f(_Alignas(0) int arg);", "int n=_Alignof(void);", "int n=_Alignof(int[]);",
		"int n=_Alignof(3);", "int n=__djnz51_offsetof(int, x);",
		"int n=__djnz51_offsetof(struct S, missing);", "int n=__djnz51_offsetof(struct S, x.y);",
	} {
		if _, err := Parse([]byte("struct S {int x;};" + decl + "void main(void){}")); err == nil {
			t.Errorf("accepted %q", decl)
		}
	}
}

func TestOffsetofArrayPaths(t *testing.T) {
	const decl = `
 typedef struct {char code; unsigned data[2][3]; unsigned ready:1;} Row;
 typedef struct {char tag; Row rows[3];} Packet;
 Packet packet;
 enum { I=1 };
 `
	mustParseIR(t, decl+`
 static_assert(__djnz51_offsetof(Packet,rows) == 1);
 static_assert(__djnz51_offsetof(Packet,rows[I+1]) == 1+2*sizeof(Row));
 static_assert(__djnz51_offsetof(typeof(packet),rows[1].data[1]) == 1+sizeof(Row)+7);
 static_assert(__djnz51_offsetof(Packet,rows[1].data[1][2]) == 1+sizeof(Row)+11);
 void main(void){}
 `)
	for _, path := range []string{"rows[3]", "rows[-1]", "rows[i++]", "rows[0].ready", "rows[0].data[0][3]", "tag[0]", "rows.code"} {
		if _, err := Parse([]byte(decl + "void main(void){int i=0; unsigned off=__djnz51_offsetof(Packet," + path + ");}")); err == nil {
			t.Errorf("accepted %s", path)
		}
	}
}
