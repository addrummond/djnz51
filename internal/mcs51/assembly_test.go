package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"strings"
	"testing"
)

func TestInlineAssembly(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       func(byte) byte
	}{
		{"swap", `__asm__("SWAP A" : "+a"(x)); return x;`, func(x byte) byte { return x<<4 | x>>4 }},
		{"inferA", `__asm__("SWAP %0" : "+"(x)); return x;`, func(x byte) byte { return x<<4 | x>>4 }},
		{"mul", `unsigned char y=19; __asm__ volatile("MUL AB" : "+a"(x), "+b"(y)); return x^y;`, func(x byte) byte { return x*19 ^ byte(uint16(x)*19>>8) }},
		{"mixed", `unsigned char y;__asm__("MOV A,%[v]\nSWAP A\n" "ANL A,%2\nMOV %0,A" : [y] "=&r"(y): [v] "r"(x),"i"(3*5):"a","cc","memory");return y;`, func(x byte) byte { return x >> 4 }},
		{"loop", `__asm__("loop: INC %0\nDJNZ %1,loop" : "+d"(x) : "r"(5));return x;`, func(x byte) byte { return x + 5 }},
		{"live", `unsigned char y=x+18; __asm__("MOV R5,#0\nMOV R7,#0\nCLR A\nMOV R2,#0\nMOV R3,#0\nMOV R4,#0\nMOV R6,#0");return x^y;`, func(x byte) byte { return x ^ (x + 18) }},
		{"const", `__asm__("ADD A,%[increment]" : "+a"(x):[increment] "rdi"(7));return x;`, func(x byte) byte { return x + 7 }},
		{"carry", `unsigned char y=x&1; __asm__("RLC A" : "+a"(x),"+c"(y));return x+y;`, func(x byte) byte { return x<<1 + (x & 1) + (x >> 7) }},
		{"bit", `_Bool y=x; __asm__("CPL %0" : "+bit"(y));return y;`, func(x byte) byte {
			if x == 0 {
				return 1
			}
			return 0
		}},
		{"infer", `unsigned char y;__asm__("MOV %0,%1" : "="(y) : ""(x));return y;`, func(x byte) byte { return x }},
		{"ptr", `__asm__("MOVX @%1,A\nCLR A\nMOVX A,@%1" : "+a"(x) : "p"(0x23));return x;`, func(x byte) byte { return x }},
		{"fixed", `unsigned char y=x+1,z=x+2; __asm__("MOV R5,#0\nADD A,%1\nADD A,%2" : "+a"(x) : "r"(y),"rd"(z));return x;`, func(x byte) byte { return x*3 + 3 }},
		{"twoDirect", `unsigned char y=x+1; __asm__("MOV %0,%1" : "=d"(x) : "d"(y));return x;`, func(x byte) byte { return x + 1 }},
		{"indexed", `unsigned char a[2]; __asm__("MOV A,%1\nCPL A" : "=a"(a[x&1]) : "r"(x));return a[x&1];`, func(x byte) byte { return ^x }},
		{"volatile", `__asm__("NOP\nNOP\nNOP");return x;`, func(x byte) byte { return x }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `volatile unsigned char command,sample,response;
 unsigned char f(unsigned char x){` + tc.body + `}
 void main(){while(1){if(command==3){while(1){}}response=f(sample);}}`
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			t.Log(out.Listing)
			if !strings.Contains(out.Listing, "INLINE") {
				t.Fatal("missing assembly")
			}
			if tc.name == "swap" {
				pc := uint32(out.Map.Code["f"])
				if out.Image[pc] != 0xc4 || out.Image[pc+1] != 0x22 {
					t.Fatal("expected SWAP A and RET")
				}
			}
			if tc.name == "volatile" && strings.Count(out.Listing, "INLINE NOP") != 3 {
				t.Fatal("lost timing instruction")
			}
			in := []byte{0, 1, 2, 15, 16, 37, 128, 253, 255}
			var want []byte
			for _, x := range in {
				want = append(want, tc.want(x))
			}
			runStorage(t, src, out, in, want)
		})
	}
}

func TestAssemblyInterrupt(t *testing.T) {
	out, err := Compile([]byte(`[[djnz51::interrupt(4)]] void uart() {__asm__("MOV R7,#0\nMUL AB\nINC DPTR" ::: "r2");} void main(){}`), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"[208]", "[224]", "[240]", "[130]", "[131]", "[7]", "[2]"} {
		if !strings.Contains(out.Listing, "PUSH "+r) || !strings.Contains(out.Listing, "POP "+r) {
			t.Fatal(out.Listing)
		}
	}
}

func TestAssemblyCache(t *testing.T) {
	cache := buildCache{dir: t.TempDir()}
	for _, op := range []string{"SWAP", "RL", "RL", "SWAP"} {
		units := []ir.Unit{{Name: "main.c", Source: []byte(`void g(void);void main(){g();}`)}, {Name: "g.c", Source: []byte(`volatile unsigned char v;void g(){__asm__("` + op + ` A\nINC A" : "+a"(v));}`)}}
		var listing SourceListing
		out, err := cache.measure(units, Options{Listing: &listing})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.Listing, "INLINE "+op+" A") || len(listing.Rows) != strings.Count(out.Listing, "\n") {
			t.Fatal(out.Listing)
		}
		if _, exists := out.Map.Code["g"]; exists {
			t.Fatal("expected inlined helper")
		}
	}
}

func TestAssemblyDiagnostics(t *testing.T) {
	for _, stmt := range []string{
		`__asm__("MOV A,%1" : "=a"(x):"i"(x));`,
		`__asm__("NOP" : "=r"(w));`,
		`__asm__("NOP" : "a"(x));`,
		`__asm__("NOP" : "+a"(x) : "a"(x));`,
		`__asm__("NOP" : "+a"(x) :: "a");`,
		`__asm__("NOP" : "+q"(x));`,
		`__asm__("NOP" ::: "bad");`,
		`__asm__("NOP" : [v] "+r"(x) : [v] "r"(x));`,
		`__asm__("NOP" : "=r"(k));`,
		`__asm__("NOP" : : "r"(w));`,
	} {
		_, err := Compile([]byte("void main(){unsigned char x=1;const unsigned char k=2;int w=3;"+stmt+"}"), false)
		if err == nil {
			t.Errorf("accepted %s", stmt)
		}
	}
}

// Keep both caller and callee values live while the block takes over
// argument registers. Local labels must be independent across blocks.
func TestAssemblyAcrossCall(t *testing.T) {
	const src = `
 typedef unsigned char byte;
 volatile byte command,sample,response;
 byte mix(byte x, byte y, byte z){
   byte a=y, b=z;
   __asm__("MOV R5,#0\nMOV R4,#0\nMOV R3,#0\n"
           "ADD A,%[first]\nADD A,%[second]\n"
           "again: RL A\nDJNZ %3,again"
           : "+a"(x) : [first] "r"(y), [second] "r"(z), "r"(2));
   __asm__("again: INC %0\nDJNZ %1,again" : "+d"(x) : "p"(3));
   return x ^ a ^ b;
 }
 void main(){
   while(1){
     if(command==3){while(1){}}
     byte x=sample, y=x*3, z=x+71, keep=x^55;
     byte v=mix(x,y,z);
     response=v+keep+x;
   }
 }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	in := make([]byte, 256)
	want := make([]byte, len(in))
	for i := range in {
		x := byte(i)
		in[i] = x
		y, z := x*3, x+71
		sum := x + y + z
		mix := ((sum<<2 | sum>>6) + 3) ^ y ^ z
		want[i] = mix + (x ^ 55) + x
	}
	runStorage(t, src, out, in, want)
}
