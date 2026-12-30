package mcs51

import (
	"fmt"
	"math/bits"
	"testing"
)

// Compare the entire 32-bit result, including sign extension. Inputs are
// written after startup, so the optimizer cannot substitute their values.
func historicalPair(t *testing.T, decl, body string, want func(byte, byte) uint32) {
	t.Helper()
	src := `volatile unsigned char left,right;
 volatile unsigned long result;
 ` + decl + `
 void main(void){
 unsigned char x=left,y=right;
 ` + body + "\n}"
	m := buildTestImage(t, src)
	for k := range 65536 {
		x, y := byte(k), byte(k>>8)
		m.start()
		m.write("left", uint64(x))
		m.write("right", uint64(y))
		m.until("@halt")
		if got, w := m.read("result"), uint64(want(x, y)); got != w {
			t.Fatalf("x=%d y=%d got %#x want %#x\n%s", x, y, got, w, src)
		}
	}
}

func TestHistoricalPairs(t *testing.T) {
	t.Run("unsigned-divrem", func(t *testing.T) {
		historicalPair(t, "", `
 unsigned a=((unsigned)x<<8)|y;
 unsigned b=(y|1);
 result=((unsigned long)(a/b)<<16)|(a%b);`, func(x, y byte) uint32 {
			a, b := uint32(x)<<8|uint32(y), uint32(y|1)
			return a/b<<16 | a%b
		})
	})
	t.Run("signed-divrem", func(t *testing.T) {
		historicalPair(t, "", `
 int a=((int)x-128)*253;
 int b=((int)y-128);if(!b)b=1;
 result=((unsigned long)(a/b)<<16)|(unsigned)(a%b);`, func(x, y byte) uint32 {
			a, b := (int32(x)-128)*253, int32(y)-128
			if b == 0 {
				b = 1
			}
			return uint32(a/b)<<16 | uint32(uint16(a%b))
		})
	})
	t.Run("rotate", func(t *testing.T) {
		historicalPair(t, "", `
 unsigned long a=0x98100007UL ^ ((unsigned long)x<<16) ^ y;
 unsigned char n=y&31;
 result=(a<<n)|(a>>((32-n)&31));`, func(x, y byte) uint32 {
			return bits.RotateLeft32(0x98100007^uint32(x)<<16^uint32(y), int(y&31))
		})
	})
	t.Run("conditional-update", func(t *testing.T) {
		historicalPair(t, "", `
 unsigned char data[2]={x,y};
 unsigned char j=0;
 int sum=(data[j++] += (x<y ? (int)y-128 : 256-(int)x));
 result=((unsigned long)sum<<16)|((unsigned)j<<8)|data[0];`, func(x, y byte) uint32 {
			var b byte
			if x < y {
				b = x + y - 128
			}
			return uint32(b)<<16 | 256 | uint32(b)
		})
	})
	t.Run("comparisons", func(t *testing.T) {
		historicalPair(t, "", `
 int a=(int)x-128;
 unsigned b=y;
 result=(a<b)+2*(a<y)+4*(a==y)+8*((unsigned char)a<y)+16*((long)a<b)+32*((unsigned)(a+b)<b);`, func(x, y byte) uint32 {
			a, b := int(x)-128, int(y)
			var flags uint32
			for j, c := range []bool{uint16(a) < uint16(b), a < b, a == b, byte(a) < y, a < b, uint16(a+b) < uint16(b)} {
				if c {
					flags |= 1 << j
				}
			}
			return flags
		})
	})
}

func TestHistoricalPackedUpdates(t *testing.T) {
	for _, w := range []int{1, 3, 7, 8, 9, 12, 15} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			historicalPair(t, fmt.Sprintf("struct S{unsigned n:%d;unsigned tag:%d;};", w, 16-w), `
 struct S s={x,y};
 unsigned a=(s.n+= (s.tag=y+3u));
 result=((unsigned long)a<<16)|s.n|((unsigned long)s.tag<<`+fmt.Sprint(w)+`);`, func(x, y byte) uint32 {
				tag := (uint32(y) + 3) & (1<<(16-w) - 1)
				n := (uint32(x) + tag) & (1<<w - 1)
				return n<<16 | tag<<w | n
			})
		})
	}
}

func TestHistoricalDataFlow(t *testing.T) {
	t.Run("GCC126567-load-before-store", func(t *testing.T) {
		historicalPair(t, `
 unsigned char flip(unsigned char *p,unsigned char *q,int take){
   unsigned char v;
   if(take){v=*p;*p=7;}else v=*q;
   return v;
 }`, `
 unsigned char a=x,b=y;
 unsigned v=flip(&a,&b,x<y);
 result=((unsigned long)v<<16)|((unsigned)a<<8)|b;`, func(x, y byte) uint32 {
			v := y
			if x < y {
				v = x
				x = 7
			}
			return uint32(v)<<16 | uint32(x)<<8 | uint32(y)
		})
	})
	t.Run("GCC5793-assignment-comparison", func(t *testing.T) {
		historicalPair(t, "", `
 unsigned char c;
 unsigned sum=(unsigned)x+y;
 unsigned flags=((c=sum)==255u);
 flags|=((c+=y)<x)<<1;
 result=((unsigned long)flags<<16)|c;`, func(x, y byte) uint32 {
			c := x + y
			var f uint32
			if c == 255 {
				f = 1
			}
			c += y
			if c < x {
				f |= 2
			}
			return f<<16 | uint32(c)
		})
	})
	t.Run("Clang68855-narrow-complement", func(t *testing.T) {
		historicalPair(t, "struct S{unsigned tag:3,n:13;};", `
 struct S s={x,((unsigned)x<<8)|y};
 result=(unsigned short)~s.n;`, func(x, y byte) uint32 {
			return ^((uint32(x)<<8 | uint32(y)) & 8191) & 65535
		})
	})
	t.Run("Clang107130-omitted-union-members", func(t *testing.T) {
		historicalPair(t, `
 struct Pair {unsigned char a,b;};
 union U {struct Pair p; unsigned word;};
 `, `
 union U u={.word=65535};
 u=(union U){.p={.b=x}};
 result=((unsigned)u.p.a<<8)|u.p.b;`, func(x, y byte) uint32 { return uint32(x) })
	})
	t.Run("Clang107239-wide-arm-copy", func(t *testing.T) {
		historicalPair(t, `
 struct Pair {unsigned a,b;};
 union U {unsigned char tiny;struct Pair p;};
 `, `
 union U u={.p={x+256u,y+512u}},v={0};
 v=u;
 result=((unsigned long)v.p.a<<16)|v.p.b;`, func(x, y byte) uint32 { return (uint32(x)+256)<<16 | (uint32(y) + 512) })
	})
	t.Run("GCC126490-logical-value", func(t *testing.T) {
		historicalPair(t, "", `
 unsigned char a=(x&y)!=0,b=x<y;
 result=((a&b)==(a^b)) | ((unsigned long)((x&y)==(x^y))<<16);`, func(x, y byte) uint32 {
			var v uint32
			if x&y == 0 && x >= y {
				v = 1
			}
			if x|y == 0 {
				v |= 65536
			}
			return v
		})
	})
	t.Run("Clang45191-wrap-flags", func(t *testing.T) {
		historicalPair(t, "", `
 unsigned a=((unsigned)x<<8)|y, b=(unsigned)y*257u;
 unsigned c=a;
 unsigned flags=((c+=b)<a);
 flags+=2*((unsigned)(c-a)>0);
 result=((unsigned long)flags<<16)|c;`, func(x, y byte) uint32 {
			a, b := uint16(x)<<8|uint16(y), uint16(y)*257
			c := a + b
			var f uint32
			if c < a {
				f = 1
			}
			if b != 0 {
				f += 2
			}
			return f<<16 | uint32(c)
		})
	})
}

func TestHistoricalOverlap(t *testing.T) {
	t.Run("LLVM69744-overlapping-loop", func(t *testing.T) {
		historicalPair(t, `
 void update(unsigned char *p,unsigned char *q){
   for(unsigned i=0;i<4;i++) p[i]+=q[i];
 }`, `
 unsigned char a[5]={x,y,1,2,3};
 if(x<y)update(a+1,a);else update(a,a+1);
 result=((unsigned long)a[0]<<24)|((unsigned long)a[1]<<16)|((unsigned)a[3]<<8)|a[4];`, func(x, y byte) uint32 {
			a := [5]byte{x, y, 1, 2, 3}
			for i := range 4 {
				if x < y {
					a[i+1] += a[i]
				} else {
					a[i] += a[i+1]
				}
			}
			return uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[3])<<8 | uint32(a[4])
		})
	})
	t.Run("GCC93434-snapshot", func(t *testing.T) {
		historicalPair(t, "struct S{unsigned char a,b;};", `
 struct S s={x,y},copy;
 unsigned long n=0;
 for(unsigned i=0;i<2;i++){
   s.a+=s.b;
   copy=s;
   s.b+=s.a;
   n=(n<<16)|((unsigned)copy.a<<8)|copy.b;
 }
 result=n;`, func(x, y byte) uint32 {
			var n uint32
			for range 2 {
				x += y
				n = n<<16 | uint32(x)<<8 | uint32(y)
				y += x
			}
			return n
		})
	})
	t.Run("LLVM107130-union-array", func(t *testing.T) {
		historicalPair(t, `
 union U {unsigned word; unsigned char bytes[2];};
 struct Box {union U u[2];};`, `
 struct Box b={.u[0].bytes={x,y},.u[1].word=0x1234};
 result=((unsigned long)b.u[1].word<<16)|((unsigned)b.u[0].bytes[1]<<8)|b.u[0].bytes[0];`, func(x, y byte) uint32 {
			return 0x12340000 | uint32(y)<<8 | uint32(x)
		})
	})
	t.Run("LLVM31000-loop-bound", func(t *testing.T) {
		historicalPair(t, "volatile unsigned char gate;", `
 unsigned limit=(x&7)+1, n=0, unused;
 for(unsigned i=0;i<limit;i++){
   ++n;
   if(gate) if(unused!=x) ++n;
   limit=(x&7)+1+(y&7);
 }
 result=n;`, func(x, y byte) uint32 { return uint32((x & 7) + 1 + (y & 7)) })
	})
	t.Run("GCC78447-shift-extract", func(t *testing.T) {
		historicalPair(t, "", `
 unsigned a=((unsigned)x<<8)|y;
 unsigned n=y&15;
 unsigned char hi=(a>>n)>>8,lo=a>>n;
 result=((unsigned long)hi<<24)|((unsigned)lo<<8)|((a>>n)>>(15-n));`, func(x, y byte) uint32 {
			a := uint32(x)<<8 | uint32(y)
			v := a >> (y & 15)
			return v>>8<<24 | (v&255)<<8 | a>>15
		})
	})
}
