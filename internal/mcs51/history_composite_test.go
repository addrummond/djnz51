package mcs51

import "testing"

// C11 6.2.7p3 and 6.5.15p6. The composite array type determines
// both the size and whether sizeof evaluates the conditional.
func TestHistoricalCompositeRow(t *testing.T) {
	for _, tc := range []struct {
		name, bound string
		want        uint32
	}{
		{"incomplete", "", 0x106},
		{"fixed", "3", 6},
		{"variable", "n", 0x106},
	} {
		t.Run(tc.name, func(t *testing.T) {
			equivalentImages(t, "", `
 unsigned n=3, a[3], i=0;
 unsigned (*p)[n]=&a, (*q)[`+tc.bound+`]=&a;
 unsigned size=sizeof *(i++, @);
 result=(i<<8)|size;`, []string{"x?p:q", "x?q:p"}, func(byte) uint32 { return tc.want })
		})
	}
}

// A cast of an integer constant zero to void * is still a null pointer
// constant (C11 6.3.2.3p3). A variable of the same type is not.
func TestHistoricalConditionalNull(t *testing.T) {
	equivalentImages(t, "", `
 B a[3]={x,2,3}; B (*p)[3]=&a;
 result=sizeof *(@);`, []string{"x?p:0", "x?(void *)0:p", "x?p:(void *)(3-3)", "x?(int)0:p"}, func(byte) uint32 { return 3 })
	equivalentImages(t, "", `
 B a=x; const B *p=&a; volatile void *q=0;
 result=_Generic((@),const volatile void *:1, default:2);`, []string{"x?p:q", "x?q:p"}, func(byte) uint32 { return 1 })
}

func TestHistoricalConditionalPointerQualifiers(t *testing.T) {
	equivalentImages(t, "", `
 B *restrict const *p=0;
 B *volatile *q=0;
 result=_Generic((@),B *restrict const volatile *:1,default:2);`, []string{"x?p:q", "x?q:p"}, func(byte) uint32 { return 1 })
}

func TestHistoricalNullConversions(t *testing.T) {
	equivalentImages(t, `
 typedef B (*F)(B);
 B inc(B v){return v+1;}
 B missing(F f){return f==0;}`, `
 B *p=&x;
 F f=x?inc:@;
 B n=missing(@);
 if(x&1)p=@;
 B v=f!=@?f(x):17;
 f=@;
 result=((unsigned long)v<<16)|(n<<8)|((@==p)<<1)|(f==0);`,
		[]string{"0", "(unsigned)0", "(3-3)", "(void *)0", "(void *)(1-1)"}, func(x byte) uint32 {
			v := x + 1
			if x == 0 {
				v = 17
			}
			return uint32(v)<<16 | 0x101 | uint32(x&1)<<1
		})
}

func TestHistoricalConditionalCompoundArray(t *testing.T) {
	equivalentImages(t, "typedef struct { B a,b; } S;", `
 B n=x, v=17;
 if(x&1) v=@;
 result=((unsigned)v<<8)|n;`, []string{
		"((S[]){{1,3},{2,n++}})[1].b",
		"1[(S[2]){{1,3},{2,n++}}].b",
		"(*(&(S[]){{1,3},{2,n++}}))[1].b",
		"((S[][2]){{{1,3},{2,n++}}})[0][1].b",
		"((S[]){{2,n++}})[0].b",
		"(*((B *[]){&n})[0])++",
	}, func(x byte) uint32 {
		if x&1 == 0 {
			return 17<<8 | uint32(x)
		}
		return uint32(x)<<8 | uint32(x+1)
	})
}

// The outer bound comes from the VLA and the inner stride remains
// three elements, including when the incomplete type is the first arm.
func TestHistoricalCompositeMatrix(t *testing.T) {
	equivalentImages(t, "", `
 unsigned n=2;
 B a[2][2][3];
 B (*p)[n][3]=a, (*q)[][3]=a;
 B (*row)[3]=a[1];
 result=((@)[1]+1)-row;`, []string{"x?p:q", "x?q:p", "p"}, func(byte) uint32 { return 1 })
}

func TestHistoricalCompoundArrayAddress(t *testing.T) {
	equivalentImages(t, `
 typedef struct { B a,b; } S;
 S *g=(S[]){{3,19}};
 S a[1]={{3,19}};
 struct W { S a[1]; } w={{{3,19}}};`, `
 S *p=@;
 p->b+=x;
 result=((unsigned)p->a<<8)|p->b;`, []string{"g", "a", "w.a", "(S[]){{3,19}}", "*(&(S[1]){{3,19}})"}, func(x byte) uint32 { return 3<<8 | uint32(x+19) })
}

func TestHistoricalPointerLiteral(t *testing.T) {
	equivalentImages(t, "", `
 B a[2]={x,17};
 B *p=a;
 result=@;`, []string{
		"*++p",
		"*++(B *){a}",
		"*++*(&(B *){a})",
		"*++(B *[]){a}[0]",
		"(*(B (*)[2]){&a})[1]",
	}, func(byte) uint32 { return 17 })
}

func TestHistoricalLiteralMemberAddress(t *testing.T) {
	for _, base := range []string{"s", "((S){31,14,22})", "((S[]){{31,14,22}})[0]", "((S[]){{0},{31,14,22}})[1]"} {
		t.Run(base, func(t *testing.T) {
			equivalentImages(t, `
 typedef struct { B first; unsigned middle; B last; } S;
 S s={31,14,22};
 unsigned *p=&`+base+`.middle;
 B *q=&`+base+`.last;`, `
 @+=x;
 result=((unsigned long)*p<<8)|*q;`, []string{"*p", "p[0]"}, func(x byte) uint32 { return (uint32(x)+14)<<8 | 22 })
		})
	}
}

func TestHistoricalLiteralTagScope(t *testing.T) {
	equivalentImages(t, "", `
 B *p=&(@).value;
 struct Item copy={3,*p};
 result=((unsigned)copy.value<<8)|x;`, []string{
		"(struct Item { B pad,value; }){1,x++}",
		"((struct Item { B pad,value; }[]){{1,x++}})[0]",
	}, func(x byte) uint32 { return uint32(x)<<8 | uint32(x+1) })
}
