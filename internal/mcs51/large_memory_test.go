package mcs51

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/target"
)

func deviceMachine(t *testing.T, name, src string) *imageMachine {
	t.Helper()
	file := filepath.Join(t.TempDir(), "case.c")
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	dev, err := target.Parse(name)
	if err != nil {
		t.Fatal(err)
	}
	out, err := CompileFilesWithOptions([]string{file}, nil, nil, Options{Target: dev})
	if err != nil {
		t.Fatal(err)
	}
	m := &imageMachine{t: t, out: out}
	m.cpu.Target = dev
	for addr, v := range out.Image {
		m.cpu.Code[addr] = v
	}
	return m
}

func TestXDATAExtent(t *testing.T) {
	for _, name := range []string{"efm8ub1", "efm8ub2", "efm8lb1", "efm8sb1"} {
		t.Run(name, func(t *testing.T) {
			dev, _ := target.Parse(name)
			n := dev.AllocatableXDATA()
			m := deviceMachine(t, name, fmt.Sprintf(`
 [[djnz51::xdata]] volatile unsigned char buf[%d] = {[%d]=37};
 volatile unsigned char result;
 void main(void){ result=buf[sizeof(buf)-1]; }`, n, n-1))
			for i := range m.cpu.XRAM {
				m.cpu.XRAM[i] = 0xaa
			}
			m.start()
			for i, b := range m.cpu.XRAM[:n+1] {
				want := byte(0)
				if i == n-1 {
					want = 37
				}
				if i == n {
					want = 0xaa
				}
				if b != want {
					t.Fatalf("XDATA[%#x] = %d, want %d", i, b, want)
				}
			}
			m.until("@halt")
			if m.read("result") != 37 {
				t.Fatal(m.read("result"))
			}
		})
	}
}

func TestMultiPageRecords(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 struct Box { unsigned char prefix[300]; unsigned suffix; unsigned char rows[2][300]; };
 union State { unsigned char bytes[400]; struct { unsigned char pad[350]; unsigned word; } fields; };
 struct Box box = { .suffix = 3, .rows[1][299] = 5 };
 union State state = { .fields.word = 0x1234 };
 volatile unsigned index, result;
 void main(void) {
    box.rows[0][index++] = 7;
    box.suffix += box.rows[1][index];
    result = box.suffix + box.rows[0][index - 1] + state.bytes[index + 51];
 }`)
	m.start()
	m.write("index", 298)
	m.until("@halt")
	if got := m.read("result"); got != 0x43 {
		t.Fatalf("got %#x", got)
	}
}

func TestLargePointerDifferential(t *testing.T) {
	for _, name := range []string{"efm8ub2", "efm8lb1"} {
		t.Run(name, func(t *testing.T) {
			m := deviceMachine(t, name, `
 unsigned words[503];
 unsigned *volatile mid = words+300;
 volatile int offset;
 volatile unsigned value, result, distance;
 void main(void){
    unsigned *p = mid + offset;
    *p = value;
    result = words[300+offset];
    distance = (words+503)-p;
 }`)
			r := rand.New(rand.NewSource(7851))
			for k := range 256 {
				i := r.Intn(503)
				if k < 6 {
					i = []int{0, 127, 128, 255, 256, 502}[k]
				}
				v := uint64(1 + r.Intn(65535))
				m.start()
				m.write("offset", uint64(i-300))
				m.write("value", v)
				m.until("@halt")
				if got := m.read("result"); got != v || m.read("distance") != uint64(503-i) {
					t.Fatalf("i=%d got %#x want %#x distance=%d", i, got, v, m.read("distance"))
				}
			}
		})
	}
}

func TestPointerRepresentations(t *testing.T) {
	for _, name := range []string{"efm8ub2", "efm8lb1"} {
		t.Run(name, func(t *testing.T) {
			dev, _ := target.Parse(name)
			address, n, xbase, ibase := 0x6100, 2, 0x8000, 0xff00
			if dev.FarPointers() {
				address, n, xbase, ibase = 0x9100, 3, 0xfe0000, 0xff0000
			}
			m := deviceMachine(t, name, fmt.Sprintf(`
 #include <stdint.h>
 #include <stdarg.h>
 #include <stdatomic.h>
 static_assert(sizeof(atomic_uintptr_t)==sizeof(void*));
 typedef unsigned char byte;
 static_assert(sizeof(void*)==%d && sizeof(uintptr_t)==sizeof(void*));
 static_assert(sizeof(void (*)(void))==2);
 [[djnz51::code_at(%d)]] const byte rom[600];
 [[djnz51::xdata]] byte buf[600];
 [[djnz51::idata]] byte small;
 struct Item { byte tag; const byte *address; };
 static_assert(sizeof(struct Item)==sizeof(void*)+1);
 const byte *const table[]={&buf[511],&small,rom+500};
 const byte *volatile p=rom+500;
 volatile byte which, result, first;
 volatile uintptr_t repr;
 byte read_arg(byte n,...){
    va_list ap;
    va_start(ap,n);
    const byte *ptr=va_arg(ap,const byte*);
    va_end(ap);
    return *ptr;
 }
 void main(void){
    small=77;
    buf[511]=88;
    first=*p;
    p=table[which];
    repr=(uintptr_t)p;
    result=read_arg(0,(const byte*)repr);
 }`, n, address))
			m.cpu.Code[address+500] = 99
			for i, expect := range []int{xbase + m.out.Map.Locations["buf"].Address + 511, ibase + m.out.Map.Locations["small"].Address, address + 500} {
				m.start()
				m.write("which", uint64(i))
				m.until("@halt")
				if m.read("first") != 99 || m.read("result") != []uint64{88, 77, 99}[i] || m.read("repr") != uint64(expect) {
					t.Fatalf("i=%d first=%d result=%d repr=%#x want %#x", i, m.read("first"), m.read("result"), m.read("repr"), expect)
				}
			}
		})
	}
}

func TestFarCompactCursor(t *testing.T) {
	m := deviceMachine(t, "efm8lb1", `
 unsigned char buf[600];
 unsigned char *cursor;
 volatile unsigned index;
 volatile unsigned char result;
 void main(void){
    cursor=buf+index;
    *cursor++=7;
    *cursor=17;
    result=buf[index]+buf[index+1]+sizeof(cursor);
 }`)
	if m.out.Map.PointerBytes["cursor"] != 2 {
		t.Fatal(m.out.Map.PointerBytes)
	}
	for _, i := range []int{0, 255, 511, 598} {
		m.start()
		m.write("index", uint64(i))
		m.until("@halt")
		if m.read("result") != 27 {
			t.Fatalf("%d: got %d", i, m.read("result"))
		}
	}
}

func TestPageZeroCursor(t *testing.T) {
	for _, name := range []string{"efm8ub2", "efm8lb1"} {
		m := deviceMachine(t, name, `
 typedef unsigned char B;
 volatile unsigned result, i;
 [[djnz51::xdata]] B a[22];
 B *p;
 void main(void){p=a+(i-300); *p=42; result=a[0];}`)
		m.start()
		m.write("i", 300)
		m.until("@halt")
		if m.read("result") != 42 {
			t.Fatal(name, m.read("result"))
		}
		if m.out.Map.PointerBytes["p"] != 1 {
			t.Fatal(name, m.out.Map.PointerBytes)
		}
	}
}

// Compare machine-level generic dispatch, including the stored tag byte,
// against an independent byte-addressed model with the same input stream.
func TestPointerTableDifferential(t *testing.T) {
	for _, name := range []string{"efm8ub2", "efm8lb1"} {
		t.Run(name, func(t *testing.T) {
			m := deviceMachine(t, name, `
 #include <stdint.h>
 typedef unsigned char byte;
 [[djnz51::xdata]] byte data[1050];
 [[djnz51::idata]] byte local[12];
 const byte rom[1050]={[1]=19,[255]=87,[300]=42,[1024]=39};
 const byte *volatile pointers[3]={data,local,rom};
 volatile unsigned index;
 volatile byte which;
 volatile byte result;
 volatile uintptr_t bits;
 void main(void){
   const byte *p=pointers[which]+index;
   bits=(uintptr_t)p;
   result=*p;
 }`)
			randSrc := rand.New(rand.NewSource(7351))
			xbase, ibase := 0x8000, 0xff00
			if m.cpu.Target.FarPointers() {
				xbase, ibase = 0xfe0000, 0xff0000
			}
			code := m.out.Map.Code["rom"]
			if code == 0 {
				t.Fatal("missing rom")
			}
			for k := range 180 {
				m.start()
				which := k % 3
				i := randSrc.Intn(1050)
				want := byte(randSrc.Intn(256))
				var base int
				switch which {
				case 0:
					base = m.out.Map.Locations["data"].Address
					m.cpu.XRAM[base+i] = want
					base += xbase
				case 1:
					i %= 12
					base = m.out.Map.Locations["local"].Address
					m.cpu.IRAM[base+i] = want
					base += ibase
				case 2:
					base = code
					if k%2 == 0 {
						i = []int{1, 255, 300, 1024}[randSrc.Intn(4)]
					}
					want = m.cpu.Code[code+i]
				}
				m.write("index", uint64(i))
				m.write("which", uint64(which))
				m.until("@halt")
				if m.read("bits") != uint64(base+i) || m.read("result") != uint64(want) {
					t.Fatalf("case %d, address %#x returned %#x, want %#x at %#x", k, m.read("bits"), m.read("result"), want, base+i)
				}
			}
		})
	}
}

func TestCompactHighPage(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 [[djnz51::xdata]] unsigned char a[256], b[256];
 unsigned char *pa, *pb;
 volatile unsigned char i, result;
 void main(void){
    pa=a+i; pb=b+i;
    *pa=22; *pb=33;
    result=a[i]+b[i];
 }`)
	if m.out.Map.PointerBytes["pa"] != 1 || m.out.Map.PointerBytes["pb"] != 1 {
		t.Fatal(m.out.Map.PointerBytes)
	}
	for _, i := range []uint64{0, 1, 254, 255} {
		m.start()
		m.write("i", i)
		m.until("@halt")
		if m.read("result") != 55 {
			t.Fatal(i, m.read("result"))
		}
	}
}

func TestFarTableCursor(t *testing.T) {
	m := deviceMachine(t, "efm8lb1", `
 const unsigned char buf[600]={[255]=3,[256]=7,[511]=9,[512]=17};
 const unsigned char *cursor;
 volatile unsigned index;
 volatile unsigned char result;
 void main(void){
    cursor=&buf[index];
    unsigned char a=*cursor++;
    result=a+*cursor;
 }`)
	if m.out.Map.PointerBytes["cursor"] != 2 {
		t.Fatal(m.out.Map.PointerBytes)
	}
	for i, want := range map[uint64]uint64{255: 10, 511: 26} {
		m.start()
		m.write("index", i)
		m.until("@halt")
		if m.read("result") != want {
			t.Fatal(i, m.read("result"))
		}
	}
}

func TestMultiPageVLA(t *testing.T) {
	for _, name := range []string{"efm8ub2", "efm8lb1"} {
		m := deviceMachine(t, name, `
 volatile unsigned n,result;
 void main(void){
    unsigned words[n];
    words[0]=11;
    words[n-1]=17;
    result=sizeof(words)+words[0]+words[n-1];
 }`)
		for _, n := range []uint64{130, 256, 511, 1024} {
			m.start()
			m.write("n", n)
			m.until("@halt")
			if m.read("result") != 2*n+28 {
				t.Fatal(name, n, m.read("result"))
			}
		}
	}
}

func TestVariadicAddressSpaces(t *testing.T) {
	for _, dev := range []string{"efm8ub2", "efm8lb1"} {
		m := deviceMachine(t, dev, `
#include <stdarg.h>
[[djnz51::idata]] char a[2];
[[djnz51::xdata]] char b[2];
volatile unsigned char choose, result;
unsigned char read_args(va_list ap) {
    const char *s=va_arg(ap,const char*);
    int skip=va_arg(ap,int);
    if(skip) s=va_arg(ap,const char*);
    return s[1];
}
unsigned char forward(int n,...) {
    va_list ap;
    va_start(ap,n);
    unsigned char v=read_args(ap);
    va_end(ap);
    return v;
}
void main(void) {
    a[1]=17;
    b[1]=31;
    if(choose&2) result=forward(0,"AZ",choose&1,a);
    else result=forward(0,b,choose&1,"CD");
}`)
		for input, want := range []uint64{31, 'D', 'Z', 17} {
			m.start()
			m.write("choose", uint64(input))
			m.until("@halt")
			if got := m.read("result"); got != want {
				t.Fatalf("%s case %d got %d, want %d", dev, input, got, want)
			}
		}
	}
}
