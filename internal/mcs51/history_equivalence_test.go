package mcs51

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Each spelling gets its own linked image. Comparing each to the same
// independent calculation catches errors shared by multiple spellings.
func equivalentImages(t *testing.T, decl, body string, forms []string, want func(byte) uint32) {
	t.Helper()
	for _, form := range forms {
		t.Run(form, func(t *testing.T) {
			src := "typedef unsigned char B; volatile B input; volatile unsigned long result;\n" + decl + "\nvoid main(void){B x=input;\n" + strings.ReplaceAll(body, "@", form) + "\n}"
			t.Log(src)
			if os.Getenv("DJNZ51_TEST_CLANG") == "1" {
				cmd := exec.Command("clang", "-target", "msp430", "-ffreestanding", "-funsigned-char", "-std=c11", "-pedantic-errors", "-fsyntax-only", "-x", "c", "-")
				cmd.Stdin = strings.NewReader(src)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("clang: %v\n%s", err, out)
				}
			}
			m := buildTestImage(t, src)
			for i := range 256 {
				m.start()
				m.write("input", uint64(i))
				m.until("@halt")
				if got, w := m.read("result"), uint64(want(byte(i))); got != w {
					t.Fatalf("input %d got %#x want %#x", i, got, w)
				}
			}
		})
	}
}

func TestHistoricalEquivalentAccess(t *testing.T) {
	for _, typ := range []string{"B", "unsigned", "unsigned long"} {
		t.Run(typ, func(t *testing.T) {
			equivalentImages(t, "typedef "+typ+" T; struct S{T a[2];};", `
  struct S s={{x, 37}}; B i=x&1;
  T v=(@)++;
  result=((unsigned long)i<<24)|((unsigned long)(B)v<<16)|((unsigned)(B)s.a[0]<<8)|(B)s.a[1];`,
				[]string{"s.a[i++]", "(i++)[s.a]", "*(s.a+i++)", "*(i++ + s.a)", "*(&s.a[i++])", "(*(&s.a))[i++]", "(&s)->a[i++]", "*(&(*(&s)).a[i++])"}, func(x byte) uint32 {
					i := x & 1
					a, b, v := x, byte(37), x
					if i == 0 {
						a++
					} else {
						v = b
						b++
					}
					return uint32(i+1)<<24 | uint32(v)<<16 | uint32(a)<<8 | uint32(b)
				})
		})
	}
}

func TestHistoricalEquivalentPointerMember(t *testing.T) {
	equivalentImages(t, "struct S {B *p;};", `
 B a[2]={x,17};struct S s={a}; B old=*(@)++;
 result=((unsigned long)old<<8)|*s.p;`, []string{"s.p", "(&s)->p", "*(&s.p)", "*(&(&s)->p)"}, func(x byte) uint32 { return uint32(x)<<8 | 17 })
}

func TestHistoricalEquivalentVLA(t *testing.T) {
	forms := []string{"*p++", "(p++)[0]", "*(p+=1)", "0[p++]", "*(p++ + 0)", "*(x&1?p++:p++)"}
	equivalentImages(t, "", "unsigned a[2][3]; unsigned (*p)[3]=a; unsigned size=sizeof @; result=((unsigned long)(p-a)<<16)|size;", forms, func(byte) uint32 { return 6 })
	for _, bound := range []string{"n", "n+0", "(unsigned)n"} {
		t.Run(bound, func(t *testing.T) {
			equivalentImages(t, "", fmt.Sprintf(`unsigned n=1+(x&3);unsigned a[2][%s];unsigned (*p)[n]=a; unsigned size=sizeof @;
 result=((unsigned long)(p-a)<<16)|size;`, bound), forms, func(x byte) uint32 { return 1<<16 | 2*uint32(1+(x&3)) })
		})
	}
}

func TestHistoricalEquivalentInitializer(t *testing.T) {
	equivalentImages(t, "struct S {B a[3]; B tail;};", "struct S s={@};result=((unsigned long)s.a[0]<<24)|((unsigned long)s.a[1]<<16)|((unsigned)s.a[2]<<8)|s.tail;", []string{"{0,x,7},31", "0,x,7,31", ".a[1]=x,7,31", ".a={[1]=x,7},31", ".a[1]=x,.a[2]=7,.tail=31"}, func(x byte) uint32 { return uint32(x)<<16 | 7<<8 | 31 })
}

func TestHistoricalEquivalentShift(t *testing.T) {
	equivalentImages(t, "", "B y=(x&1)?x:255-x;result=(unsigned)(@);", []string{"(unsigned)y<<7", "y*128", "(x&1)?(x<<7):((255-x)<<7)", "(unsigned)((unsigned long)y<<7)"}, func(x byte) uint32 {
		if x&1 == 0 {
			x = 255 - x
		}
		return uint32(x) << 7
	})
}

func TestHistoricalEquivalentMemberBase(t *testing.T) {
	equivalentImages(t, "struct S{B pad;B a[2];};", `
 struct S a[2]={{1,{x,7}},{2,{42,3}}}; struct S *p=a;
 B v=(@)++; result=((unsigned long)(p-a)<<24)|((unsigned long)v<<16)|((unsigned)a[0].a[0]<<8)|a[1].a[0];`, []string{"(p++)->a[0]", "(*p++).a[0]", "(p++)[0].a[0]", "(*(&(p++)->a))[0]", "((p+=1)-1)->a[0]"}, func(x byte) uint32 { return 1<<24 | uint32(x)<<16 | uint32(x+1)<<8 | 42 })
}

func TestHistoricalEquivalentRowParameter(t *testing.T) {
	for _, param := range []string{"B p[][n]", "B (*p)[n]", "B p[2][n]", "B p[static 2][n]"} {
		t.Run(param, func(t *testing.T) {
			for _, expr := range []string{"*p++", "p++[0]", "*(p++,p-1)", "*(1+p++-1)", "_Generic(n,unsigned:*p++,default:*p)"} {
				t.Run(expr, func(t *testing.T) {
					decl := "unsigned long size(unsigned n," + param + ") {unsigned w=sizeof " + expr + ";return ((unsigned long)sizeof p<<24)|((unsigned long)p[0][0]<<16)|w;}"
					equivalentImages(t, decl, "unsigned n=1+(x&7); B a[2][n]; a[0][0]=1; a[1][0]=x; result=size(n,@);", []string{"a"}, func(x byte) uint32 { return 2<<24 | uint32(x)<<16 | uint32(1+(x&7)) })
				})
			}
		})
	}
}

func TestHistoricalEquivalentPointerRows(t *testing.T) {
	equivalentImages(t, "", "B a=x,b=7,c=42,d=33; B *m[2][2]={{&a,&b},{&c,&d}}; B *(*p)[2]=m; B y=**(@); result=((unsigned long)(p-m)<<24)|((unsigned long)y<<16)|((unsigned)**p[0]<<8)|sizeof *p;", []string{"p++[0]", "*p++", "*(p++ + 0)", "0[p++]"}, func(x byte) uint32 { return 1<<24 | uint32(x)<<16 | 42<<8 | 4 })
}

func TestHistoricalEquivalentArrayDecay(t *testing.T) {
	equivalentImages(t, "", "unsigned n=1+(x&7); B a[2][n]; B (*p)[n]=a; unsigned size=sizeof (@); result=((unsigned long)(p-a)<<16)|size;", []string{"p++", "&*p++", "p++ + 1", "(x++,*p++)", "x?*p++:*p", "&p++[0]"}, func(x byte) uint32 { return 2 })
}

func TestHistoricalEquivalentPointerMatrixUpdate(t *testing.T) {
	for _, typ := range []string{"B", "unsigned", "unsigned long"} {
		t.Run(typ, func(t *testing.T) {
			equivalentImages(t, "typedef "+typ+" T;", `
 T a=x,b=7,c=42,d=33; T *m[2][2]={{&a,&b},{&c,&d}}; B i=x&1,j=(x>>1)&1;
 *(@)+=1; result=((unsigned long)(B)a<<24)|((unsigned long)(B)b<<16)|((unsigned)(B)c<<8)|(B)d;`, []string{"m[i][j]", "j[i[m]]", "*(*(m+i)+j)", "(*(&m[i]))[j]", "(*(&m))[i][j]", "*(&m[i][j])"}, func(x byte) uint32 {
				v := [4]byte{x, 7, 42, 33}
				v[(x&1)*2+(x>>1)&1]++
				return uint32(v[0])<<24 | uint32(v[1])<<16 | uint32(v[2])<<8 | uint32(v[3])
			})
		})
	}
}

func TestHistoricalEquivalentPointerDistance(t *testing.T) {
	equivalentImages(t, "struct S {B a,b,c;};", `
 struct S a[4];struct S *m[4]={a,a+1,a+2,a+3}; struct S **p=m+(x&3);
 result=(unsigned)(@);`, []string{"p-m", "&*p-m", "p-&m[0]", "*p-a"}, func(x byte) uint32 { return uint32(x & 3) })
}

func TestHistoricalEquivalentMemberSlots(t *testing.T) {
	equivalentImages(t, "struct S {B pad; B *v[2];};", `
 B a[2]={x,19},b[2]={42,37}; struct S s={0,{a,b}}; B i=x&1;
 B y=*(@)++;result=((unsigned long)y<<16)|((unsigned)*s.v[0]<<8)|*s.v[1];`, []string{"s.v[i]", "i[s.v]", "*(&s.v[i])", "(*(&s.v))[i]", "(&s)->v[i]"}, func(x byte) uint32 {
		if x&1 == 0 {
			return uint32(x)<<16 | 19<<8 | 42
		}
		return 42<<16 | uint32(x)<<8 | 37
	})
}

func TestHistoricalEquivalentPointerRowArgument(t *testing.T) {
	for _, param := range []string{"B *p[][2]", "B *(*p)[2]", "B *p[2][2]"} {
		t.Run(param, func(t *testing.T) {
			equivalentImages(t, "B fetch("+param+",B i){return *p[i][1];}", `
 B a=x,b=7,c=42,d=33; B *m[2][2]={{&a,&b},{&c,&d}};
 result=fetch(@,x&1);`, []string{"m", "&m[0]", "m+0", "&*m"}, func(x byte) uint32 {
				if x&1 == 0 {
					return 7
				}
				return 33
			})
		})
	}
}

func TestHistoricalEquivalentDynamicPointerRows(t *testing.T) {
	equivalentImages(t, "", `
 B a=x,b=7; unsigned n=1+(x&3); B *m[2][n]; m[0][0]=&a;m[1][0]=&b;
 B *(*p)[n]=m; unsigned size=sizeof @; result=((unsigned long)**p[0]<<16)|size;`, []string{"*p++", "(p++)[0]", "0[p++]"}, func(x byte) uint32 { return 7<<16 | 2*uint32(1+(x&3)) })
}

func TestHistoricalEquivalentDynamicSlotParameter(t *testing.T) {
	for _, param := range []string{"B *p[][n]", "B *(*p)[n]", "B *p[2][n]"} {
		t.Run(param, func(t *testing.T) {
			equivalentImages(t, "unsigned fetch(unsigned n,"+param+"){unsigned w=sizeof *p++;return ((unsigned)*p[0][0]<<8)|w;}", `
 B a=x,b=7; unsigned n=1+(x&3); B *m[2][n]; m[0][0]=&b;m[1][0]=&a;
 result=fetch(n,@);`, []string{"m", "&m[0]"}, func(x byte) uint32 { return uint32(x)<<8 | 2*uint32(1+(x&3)) })
		})
	}
}
