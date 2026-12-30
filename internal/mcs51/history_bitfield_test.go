package mcs51

import (
	"fmt"
	"testing"
)

func TestHistoricalBitFieldAssignmentValue(t *testing.T) {
	for _, width := range []int{1, 3, 7, 8, 9, 12, 15} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			decl := fmt.Sprintf("struct S{unsigned guard:1;unsigned value:%d;};", width)
			equivalentImages(t, decl, `
 struct S s={1,0}; unsigned n=(unsigned)x*257u;
 unsigned y=(@);result=((unsigned long)y<<16)|((unsigned)s.guard<<15)|s.value;`,
				[]string{"s.value=n", "s.value+=n", "s.value^=n", "(s.value=n,s.value)"}, func(x byte) uint32 { v := uint32(x) * 257 & ((1 << width) - 1); return v<<16 | 0x8000 | v })
		})
	}
}

func TestHistoricalBitFieldBoolean(t *testing.T) {
	equivalentImages(t, "struct S{unsigned a:3; _Bool b:1;unsigned c:4;};", `
 struct S s={5,0,13};unsigned y=(@);
 result=((unsigned long)y<<16)|(s.a<<8)|(s.b<<4)|s.c;`, []string{"s.b=x", "s.b+=x", "s.b|=x", "s.b=!!x", "(s.b=x,s.b)"}, func(x byte) uint32 {
		if x != 0 {
			return 0x1051d
		}
		return 0x50d
	})
}

func TestHistoricalBitFieldDispatch(t *testing.T) {
	equivalentImages(t, "struct S{unsigned guard:4;signed value:4;};", `
 struct S s={7,(int)(x&15)-8};
 switch(@){case -8:result=17;break;case -1:result=29;break;case 0:result=31;break;case 7:result=37;break;default:result=43;}`, []string{"s.value", "+s.value", "x&1?s.value:(signed char)s.value", "(long long)s.value", "(x,s.value)"}, func(x byte) uint32 {
		switch x & 15 {
		case 0:
			return 17
		case 7:
			return 29
		case 8:
			return 31
		case 15:
			return 37
		}
		return 43
	})
}

func TestHistoricalConditionalPromotion(t *testing.T) {
	equivalentImages(t, "", `
 signed char a=-1; B b=x;
 result=(@)+0L;`, []string{"x&1?a:b", "x&1?(int)a:b", "x&1?a:(int)b", "x&1?-1:b", "(x&1? a : b) + 0"}, func(x byte) uint32 {
		if x&1 != 0 {
			return 0xffffffff
		}
		return uint32(x)
	})
}

func TestHistoricalBitFieldNeighborUpdate(t *testing.T) {
	equivalentImages(t, `
 struct S {B pad; unsigned a:5;unsigned b:11;};
 unsigned set(struct S *p,B n){return p->b=n;}`, `
 struct S s={9,17,2};struct S *p=&s;
 unsigned v=(p->a+=(@));
 result=((unsigned long)s.pad<<24)|((unsigned long)v<<16)|((unsigned)s.a<<11)|s.b;`, []string{"p->b=x", "s.b=x", "set(p,x)", "x&1?(p->b=x):set(p,x)", "(s.b=x,s.b)"}, func(x byte) uint32 { v := (uint32(x) + 17) & 31; return 9<<24 | v<<16 | v<<11 | uint32(x) })
}

func TestHistoricalBitFieldConstantInitialization(t *testing.T) {
	equivalentImages(t, `
 struct S {unsigned a:3;_Bool b:1; unsigned c:4;};
 static struct S s={5,256,13};
 static const struct S t={5,256,13};`, `
 struct S r={5,256,13};struct S q={5,(unsigned)x+256,13};
 result=(@).a*256+(@).b*16+(@).c;`, []string{"s", "t", "r", "q"}, func(x byte) uint32 { return 0x51d })
}

func TestHistoricalWideCaseDispatch(t *testing.T) {
	equivalentImages(t, "typedef unsigned long long U;", `
 U v=((U)(x&7)<<40)|23;
 switch(@){
 case 23:result=11;break;
 case 0x10000000017ULL:result=12;break;
 case 0x20000000017ULL:result=13;break;
 case 0x30000000017ULL:result=14;break;
 case 0x40000000017ULL:result=15;break;
 default:result=19;}`, []string{"v", "(long long)v", "(x&1)?v:(long long)v"}, func(x byte) uint32 {
		if x&7 < 5 {
			return 11 + uint32(x&7)
		}
		return 19
	})
}
