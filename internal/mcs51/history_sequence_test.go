package mcs51

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

// Binary operators in this grammar all sequence their operands. Each leaf
// can therefore modify any object, even one touched by the preceding leaf.
type sequenceExpr struct {
	code string
	eval func(*[3]byte) byte
}

func makeSequence(r *rand.Rand, depth int) sequenceExpr {
	if depth == 0 || r.Intn(5) == 0 {
		k := r.Intn(3)
		mask := []byte{255, 7, 31}[k]
		name := []string{"a", "s.b", "s.c"}[k]
		switch r.Intn(5) {
		case 0:
			return sequenceExpr{name, func(v *[3]byte) byte { return v[k] }}
		case 1:
			return sequenceExpr{name + "++", func(v *[3]byte) byte { old := v[k]; v[k] = (old + 1) & mask; return old }}
		case 2:
			return sequenceExpr{"--" + name, func(v *[3]byte) byte { v[k] = (v[k] - 1) & mask; return v[k] }}
		case 3:
			return sequenceExpr{"(" + name + "+=13)", func(v *[3]byte) byte { v[k] = (v[k] + 13) & mask; return v[k] }}
		default:
			return sequenceExpr{"(" + name + "&1)", func(v *[3]byte) byte { return v[k] & 1 }}
		}
	}
	a, b := makeSequence(r, depth-1), makeSequence(r, depth-1)
	switch r.Intn(4) {
	case 0:
		return sequenceExpr{"(" + a.code + "," + b.code + ")", func(v *[3]byte) byte { a.eval(v); return b.eval(v) }}
	case 1:
		return sequenceExpr{"(" + a.code + "&&" + b.code + ")", func(v *[3]byte) byte {
			if a.eval(v) != 0 && b.eval(v) != 0 {
				return 1
			}
			return 0
		}}
	case 2:
		return sequenceExpr{"(" + a.code + "||" + b.code + ")", func(v *[3]byte) byte {
			if a.eval(v) != 0 || b.eval(v) != 0 {
				return 1
			}
			return 0
		}}
	default:
		c := makeSequence(r, depth-1)
		return sequenceExpr{"(" + a.code + "?" + b.code + ":" + c.code + ")", func(v *[3]byte) byte {
			if a.eval(v) != 0 {
				return b.eval(v)
			}
			return c.eval(v)
		}}
	}
}

func TestHistoricalSequencing(t *testing.T) {
	n := 64
	if s := os.Getenv("DJNZ51_SEQUENCE_CASES"); s != "" {
		var err error
		n, err = strconv.Atoi(s)
		if err != nil || n < 1 {
			t.Fatal(s)
		}
	}
	for seed := range n {
		t.Run(strconv.Itoa(seed), func(t *testing.T) {
			e := makeSequence(rand.New(rand.NewSource(int64(seed))), 3+seed%3)
			src := fmt.Sprintf(`
struct S {unsigned b:3,c:5;};
volatile unsigned char input;
volatile unsigned long result;
void main(void){
 unsigned char x=input,a=x;
 struct S s={x,x>>3};
 unsigned char z=%s;
 result=((unsigned long)z<<24)|((unsigned long)a<<16)|(s.c<<8)|s.b;
}`, e.code)
			m := buildTestImage(t, src)
			for i := range 256 {
				x := byte(i)
				v := [3]byte{x, x & 7, x >> 3}
				z := e.eval(&v)
				want := uint64(z)<<24 | uint64(v[0])<<16 | uint64(v[2])<<8 | uint64(v[1])
				m.start()
				m.write("input", uint64(i))
				m.until("@halt")
				if got := m.read("result"); got != want {
					t.Fatalf("x=%d got %#x want %#x\n%s", x, got, want, src)
				}
			}
		})
	}
}

func TestHistoricalPointerUpdates(t *testing.T) {
	for _, tc := range []struct {
		expr         string
		change, post bool
	}{
		{"(*p++)++", true, true}, {"++*p++", true, false}, {"++*(p++)", true, false}, {"(*(p++))++", true, true},
		{"(*p++)+= (x&1?1:257)", true, false}, {"*p++", false, true}, {"*(p++)", false, true},
		{"(*p)++, p++, (unsigned char)(a[0]-1)", true, true},
		{"p+=((*p)++ & 0)+1, (unsigned char)(a[0]-1)", true, true},
		{"p=p+(((*p)++ & 0)+1), (unsigned char)(a[0]-1)", true, true},
		{"*p++ = (unsigned char)(x+1)", true, false},
		{"*(p+=1) - a[1] + x", false, true},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			src := fmt.Sprintf(`volatile unsigned char input; volatile unsigned long result;
 void main(void){
 unsigned char x=input,a[2]={x,x^91};
 unsigned char *p=a;
 unsigned char z=(%s);
 result=((unsigned long)z<<24)|((unsigned long)a[0]<<16)|((unsigned)a[1]<<8)|(p-a);
 }`, tc.expr)
			m := buildTestImage(t, src)
			for i := range 256 {
				x := byte(i)
				z, a := x, x
				if tc.change {
					a++
				}
				if !tc.post {
					z = a
				}
				want := uint64(z)<<24 | uint64(a)<<16 | uint64(x^91)<<8 | 1
				m.start()
				m.write("input", uint64(i))
				m.until("@halt")
				if got := m.read("result"); got != want {
					t.Fatalf("x=%d got %#x want %#x\n%s", x, got, want, src)
				}
			}
		})
	}
}

func TestHistoricalPointerValues(t *testing.T) {
	for _, typ := range []string{"unsigned char", "unsigned", "unsigned __int24", "unsigned long", "unsigned long long"} {
		for _, e := range []string{
			"T *q=p++;",
			"T *q=p; T tmp=get(p++); if(tmp!=*q)return 0;",
			"T *q=p; T tmp=get(++p); if(tmp!=*p)return 0;",
			"T *q=p; T tmp=get(p+=1); if(tmp!=*p)return 0;",
			"T *q=p; T tmp=get(x&1?p++:p++); if(tmp!=*q)return 0;",
			"T *q=p; T *r=(p+=1); if(r!=p)return 0;",
			"T *q=p; (p++, x++);",
			"T *q=p; T *r=(p=p+1); if(r!=p)return 0;",
			"T *q=p; T *r=++p; if(r!=p)return 0;",
			"T *q=p; T tmp=*(p+=1); if(tmp!=*p)return 0;",
			"T *q=p; T tmp=*(++p); if(tmp!=*p)return 0;",
			"T *q=p; T tmp=*(p++); if(tmp!=*q)return 0;",
			"T *q=p; T tmp=*(p=p+1); if(tmp!=*p)return 0;",
			"T *q=p; T tmp=*(p)++; if(tmp!=*q)return 0;",
			"T *q=p; T *r=(p++,p); if(r!=p)return 0;",
			"T *q=p; T tmp=*(x++,p++,p); if(tmp!=*p)return 0;",
			"T *q=p; T tmp=(p++,p)[0]; if(tmp!=*p)return 0;",
			"T *q=p; T *r=(++p,p); if(r!=p)return 0;",
			"T *q=p; T *r=(p++,p--); ++p; if(r!=p)return 0;",
			"T *q=p; T *r=(p++,--p); ++p; if(r!=q)return 0;",
		} {
			t.Run(typ+"/"+e, func(t *testing.T) {
				src := fmt.Sprintf(`typedef %s T;
 volatile unsigned char input;
 volatile unsigned long result;
 T get(T *p){return *p;}
 unsigned long f(T *p,unsigned char x){
 %s
 return ((unsigned long)*q<<8)|*p;
 }
 void main(void){T a[2]={input,77};result=f(a,input);}`, typ, e)
				m := buildTestImage(t, src)
				for x := range 256 {
					m.start()
					m.write("input", uint64(x))
					m.until("@halt")
					if got, w := m.read("result"), uint64(x)<<8|77; got != w {
						t.Fatalf("x=%d got %#x want %#x\n%s", x, got, w, src)
					}
				}
			})
		}
	}
}

func TestHistoricalIndirectStatements(t *testing.T) {
	for _, tc := range []struct {
		statement     string
		first, second byte
	}{
		{"*p++;", 10, 20},
		{"*p++ += 3;", 13, 20},
		{"*p++ = 15;", 15, 20},
		{"*++p = 7;", 10, 7},
		{"*++p += 3;", 10, 23},
		{"*(p++) += 3;", 13, 20},
		{"*(p)++ += 3;", 13, 20},
		{"(*p++)++;", 11, 20},
		{"++*p++;", 11, 20},
	} {
		t.Run(tc.statement, func(t *testing.T) {
			src := fmt.Sprintf(`volatile unsigned result;
 unsigned char f(unsigned char *p){ %s return *p;}
 void main(void){unsigned char a[2]={10,20}; unsigned char v=f(a);result=((unsigned)a[0]<<8)|v;}`, tc.statement)
			m := buildTestImage(t, src)
			m.start()
			m.until("@halt")
			if got, want := m.read("result"), uint64(tc.first)<<8|uint64(tc.second); got != want {
				t.Fatalf("got %#x want %#x", got, want)
			}
		})
	}
}

func TestHistoricalPointerGrouping(t *testing.T) {
	for _, id := range []string{"p", "(p)", "((p))"} {
		for _, expr := range []string{"*%s++", "*(%s++)", "*(%s++) + 0", "(%s++)[0]", "get(%s++)", "*++%s", "*(++%s)", "get(++%s)", "*(%s++,p-1)", "*(++%s,p)"} {
			e := fmt.Sprintf(expr, id)
			t.Run(e, func(t *testing.T) {
				src := fmt.Sprintf(`volatile unsigned result;
 unsigned char get(unsigned char *p){return *p;}
 unsigned f(unsigned char *p){
 unsigned char v=%s;
 return ((unsigned)v<<8)|*p;
 }
 void main(void){unsigned char a[2]={9,15};result=f(a);}`, e)
				m := buildTestImage(t, src)
				m.start()
				m.until("@halt")
				want := uint64(0x90f)
				if strings.Contains(expr, "++%s") {
					want = 0xf0f
				}
				if got := m.read("result"); got != want {
					t.Fatalf("got %#x want %#x", got, want)
				}
			})
		}
	}
}
