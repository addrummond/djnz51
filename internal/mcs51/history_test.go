package mcs51

import (
	"math/bits"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/asm51"
)

// Original probes for failure modes reported against other C compilers.
// Drive each optimized image through all byte inputs, including boundaries
// where promotion and narrowing give different answers.
func TestHistoricalCFailures(t *testing.T) {
	for _, tc := range []struct {
		name, decl, body string
		want             func(byte) byte
	}{
		{"EGCS-loop-alias", "unsigned char cell; unsigned char bump(unsigned char *p){return ++*p;}", `
 cell=x;
 unsigned char total=0;
 for(unsigned j=0;j<4;++j){
    total+=cell;
    bump(&cell);
 }
 response=total;`, func(x byte) byte { return 4*x + 6 }},
		{"GCC21402-character-alias", "", `
 unsigned word=0x1234;
 unsigned char *b=(unsigned char *)&word;
 b[x&1]=x;
 response=word^(word>>8);`, func(x byte) byte {
			if x&1 == 0 {
				return x ^ 0x12
			}
			return x ^ 0x34
		}},
		{"LLVM76789-parameter-address", `
 unsigned char value(unsigned char v){
  unsigned char *p=&v, *end=p+1;
  unsigned char sum=0;
  while(p<end)sum+=*p++;
  return sum;
 }`, `
 response=value(x);`, func(x byte) byte { return x }},
		{"LLVM63336-back-edge", "volatile unsigned char gate;", `
 unsigned char y=1;
 gate=x&3;
 again:
 if(gate && y){y+=3;gate--;goto again;}
 response=y;`, func(x byte) byte { return 1 + 3*(x&3) }},
		{"Clang19670-nested-exit", "", `
 unsigned char count=0;
 for(unsigned a=0;a<4;a++){
    for(unsigned b=0;b<4;b++){
      if(count==(x&15))goto done;
      ++count;
    }
 }
 done:response=count;`, func(x byte) byte { return x & 15 }},
		{"Clang26994-local-address", "", `
 unsigned char n=x&7,v=x;
 unsigned char *p=&v;
 test:
 if(n){++*p;--n;goto test;}
 response=v;`, func(x byte) byte { return x + (x & 7) }},
		{"GCC14755-bitfield-loop", "struct Counter {signed int n:4; unsigned int tag:4;};", `
 struct Counter c={x&7,x>>4};
 unsigned char trips=0;
 while(c.n--){if(++trips>7)break;}
 response=trips+(c.n==-1)*8+c.tag*16;`, func(x byte) byte { return x | 8 }},
		{"GCC22043-repeated-init", "struct Packet {unsigned char head,body[3],tail;};", `
 unsigned char total=0;
 for(unsigned j=0;j<3;++j){
   struct Packet p={.body[1]=x+j};
   total+=p.head+p.body[0]+p.body[1]+p.body[2]+p.tail;
   p.body[0]=x; p.tail=1;
 }
 response=total;`, func(x byte) byte { return 3*x + 3 }},
		{"GCC21985-pointer-offset", "unsigned a[8];", `
 unsigned *p=&a[8];
 p-=8-(x&7);
 *p=x;
 response=(p-a)*11+a[x&7];`, func(x byte) byte { return x + 11*(x&7) }},
		{"GCC22051-pointer-order", "unsigned char a[16];", `
 unsigned char *p=a+(x&15),*q=a+(x>>4);
 response=(p<q)+2*(q==p)+4*(p>q);`, func(x byte) byte {
			if x&15 < x>>4 {
				return 1
			}
			if x&15 == x>>4 {
				return 2
			}
			return 4
		}},
		{"Clang13326-remainder", "int rem(unsigned char a,unsigned char b){return a%b;}", `
 response=rem(x,78);`, func(x byte) byte { return x % 78 }},
		{"Clang8542-rotate-mask", "", `
 unsigned long w=0xa5010080UL|((unsigned long)x<<8);
 unsigned long rotated=(w<<13)|(w>>19);
 response=((rotated&0x1fe00000UL)>>21)^(rotated>>5);`, func(x byte) byte {
			r := bits.RotateLeft32(0xa5010080|uint32(x)<<8, 13)
			return byte(r>>21) ^ byte(r>>5)
		}},
		// Regehr's "The Little C Function From Hell": on this target,
		// conversion back to signed char takes the low eight bits.
		{"signed-prefix-narrowing", "", `
 signed char a=(int)x-128;
 int before=a;
 response=(++a>before);
 `, func(x byte) byte {
			if x == 255 {
				return 0
			}
			return 1
		}},
		{"signed-return", "signed char negative(signed char v){return v;}", `
 int y=negative((int)(x&127)-128);
 response=(y<0)+2*(y/2<0)+4*(y<-64);`, func(x byte) byte {
			if x&127 < 64 {
				return 7
			}
			if x&127 == 127 {
				return 1
			}
			return 3
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "volatile unsigned char command,sample,response;\n" + tc.decl + `
 void main(void){for(;;){
 if(command==3)for(;;){}
 unsigned char x=sample;
 ` + tc.body + "}}"
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			var in, want [256]byte
			for j := range in {
				in[j] = byte(j)
				want[j] = tc.want(byte(j))
			}
			runStorage(t, src, out, in[:], want[:])
		})
	}
}

// GCC PR22000. Count executed port reads, since code sharing can put
// several source reads at the same address in the image.
func TestDiscardedVolatileReads(t *testing.T) {
	out, err := Compile([]byte(`
 [[djnz51::sfr(0x90)]] volatile unsigned char port;
 [[djnz51::sfr(0xa0)]] volatile unsigned char skipped;
 void main(void){
  (void)port;
  (void)(port&0);
  (void)(port,port);
  (void)(0&&skipped);
  (void)(port&&0);
 }`), false)
	if err != nil {
		t.Fatal(err)
	}
	c := atomicCPU(out)
	reads := 0
	for steps := 0; int(c.PC) != out.Map.Code["@halt"]; steps++ {
		if steps > 100 {
			t.Fatal("main did not return")
		}
		op := asm51.Format(c.Code[c.PC:], int(c.PC))
		if strings.HasSuffix(op, ", 0xA0") {
			t.Fatalf("read short-circuited port at %#x", c.PC)
		}
		if strings.HasSuffix(op, ", 0x90") {
			reads++
		}
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if reads != 5 {
		t.Fatalf("saw %d port reads, want 5\n%s", reads, out.Listing)
	}
}

// Both comparisons are dead. Each volatile byte still needs a read,
// and neither result needs a temporary in the frame.
func TestDiscardedBranchComparisons(t *testing.T) {
	out, err := Compile([]byte(`
 [[djnz51::sfr(0x90)]] volatile unsigned char port;
 [[djnz51::data]] volatile unsigned char shared;
 unsigned char owner;
 void main(void) {
   if (owner == shared && 0) port = 0;
   if (owner == port && 0) port = 1;
 }`), false)
	if err != nil {
		t.Fatal(err)
	}
	pc := out.Map.Code["main"]
	// MOV A,shared / MOV A,port / RET
	for j, want := range []byte{0xe5, byte(out.Map.Data["shared"]), 0xe5, 0x90, 0x22} {
		if out.Image[uint32(pc+j)] != want {
			t.Fatalf("expected only the two reads and return\n%s", out.Listing)
		}
	}
}
