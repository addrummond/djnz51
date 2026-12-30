package mcs51

import (
	"fmt"
	"testing"
)

// Exercise the same address as an initializer, assignment, argument and
// return value. Pack the index separately to detect repeated evaluation.
func TestCheckedRecordConversions(t *testing.T) {
	const decl = `typedef struct {B pad,v;} S;
 S a[3]={{1,3},{2,7},{4,13}}; B i;
 B read(const S *p){return p->v;}
 const S *pass(const S *p){return p;}
 `
	for _, form := range []string{"&a[i++]", "&(i++)[a]", "&_Generic(i,B:a[i++])", "a+i++", "i++ + a", "&*(a+i++)", "&(&a[1])[i++ - 1]", "_Generic(i,B:&a[i++])"} {
		t.Run(form, func(t *testing.T) {
			equivalentImages(t, decl+"const S *get(void){return "+form+";}", `
 i=x%3; @
 result=((unsigned long)i<<8)|v;`, []string{
				"const S *p=" + form + ";B v=p->v;",
				"const S *p;p=" + form + ";B v=(*p).v;",
				"B v=read(" + form + ");",
				"B v=pass(" + form + ")->v;",
				"B v=get()->v;",
			}, func(x byte) uint32 { i := x % 3; return uint32(i+1)<<8 | uint32([3]byte{3, 7, 13}[i]) })
		})
	}
}

func TestCheckedLocationConversions(t *testing.T) {
	for _, typ := range []string{"B", "unsigned", "unsigned long"} {
		t.Run(typ, func(t *testing.T) {
			equivalentImages(t, fmt.Sprintf(`typedef %s T; struct S{T v;};
 void bump(T *p){++*p;}`, typ), `
 struct S a[2]={{x},{17}};B i=x&1;
 bump(&(@));
 result=((unsigned long)i<<16)|((unsigned)(B)a[0].v<<8)|(B)a[1].v;`,
				[]string{"a[i++].v", "(i++)[a].v", "(a+i++)->v", "(*(i++ + a)).v", "(&a[i++])->v", "(&a[i++])[0].v", "_Generic(x,B:a[i++].v)"},
				func(x byte) uint32 {
					i := x & 1
					a, b := x, byte(17)
					if i == 0 {
						a++
					} else {
						b++
					}
					return uint32(i+1)<<16 | uint32(a)<<8 | uint32(b)
				})
		})
	}
}

func TestCheckedArrayDecay(t *testing.T) {
	equivalentImages(t, `typedef struct {B n;B row[2];} S;
 S a[2]={{5,{11,17}},{7,{19,23}}};
 B read(const B *p){return p[0]+p[1];}`, `
 B i=x&1; B v=read(@);
 result=((unsigned)i<<8)|v;`, []string{
		"a[i++].row", "(a+i++)->row", "(*(a+i++)).row", "(*(&a[i++])).row",
		"(*&a)[i++].row", "(*(&a[i++].row))", "_Generic(i,B:a[i++].row)",
	}, func(x byte) uint32 { i := x & 1; return uint32(i+1)<<8 | uint32([2]byte{28, 42}[i]) })
}

func TestCheckedPointerTruth(t *testing.T) {
	equivalentImages(t, `B a[2]; B i;
 B *next(void){return (i++ & 1) ? a : (B*)0;}
 _Bool truth(B *p){return p;}
 B take(_Bool b){return b;}
 struct S{_Bool b;};`, `
 i=x; @
 result=((unsigned)i<<8)|v;`, []string{
		"_Bool v=next();", "_Bool v;v=next();", "B v=take(next());", "B v=truth(next());",
		"B v=(_Bool)next();", "B v=!!next();", "struct S s={next()};B v=s.b;",
		"struct S s;*(&s.b)=next();B v=s.b;",
	}, func(x byte) uint32 { return uint32(x+1)<<8 | uint32(x&1) })
}
