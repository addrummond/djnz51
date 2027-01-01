package mcs51

import (
	"fmt"
	"strings"
	"testing"
)

func TestByteMagnitudeDivision(t *testing.T) {
	m := buildTestImage(t, `
 volatile unsigned char a,b,d;
 volatile int quotient,remainder,wide,negative;
 volatile unsigned char low;
 void main(void) {
   quotient=(a-b)/d;
   remainder=(a-b)%d;
   low=(a-b)/9;
   wide=(a-b-1)/3;
   negative=(a-b)/-7;
 }`)
	if !strings.Contains(m.out.Listing, "DIVAB") {
		t.Fatal(m.out.Listing)
	}
	for x := -255; x <= 255; x++ {
		for _, div := range []int{1, 2, 3, 9, 128, 255} {
			m.start()
			m.write("a", uint64(max(x, 0)))
			m.write("b", uint64(max(-x, 0)))
			m.write("d", uint64(div))
			m.until("@halt")
			for name, want := range map[string]int{"quotient": x / div, "remainder": x % div, "low": int(byte(x / 9)), "wide": (x - 1) / 3, "negative": x / -7} {
				if got := int(int16(m.read(name))); got != want {
					t.Fatalf("%s(%d,%d) = %d, want %d", name, x, div, got, want)
				}
			}
		}
	}
}

func TestShiftAndCarryWords(t *testing.T) {
	m := buildTestImage(t, `
 volatile unsigned a,b,half,quarter,nibble,total,wrapped,small;
 volatile unsigned char upper,field;
 void main(void) {
  unsigned x=a,y=b;
  unsigned char h=upper;
  unsigned w=(x>>1)|((unsigned)h<<15);
  half=w;
  quarter=x>>2;
  nibble=x>>4;
  field=x>>4;
  if (x < 1024u) small=1; else small=0;
  unsigned sum=x+y;
  if(sum<x) wrapped=1; else wrapped=0;
  total=sum;
 }`)
	for x := range uint64(65536) {
		y := (x*131 + 17) & 65535
		h := x >> 4 & 255
		m.start()
		m.write("a", x)
		m.write("b", y)
		m.write("upper", h)
		m.until("@halt")
		var small uint64
		if x < 1024 {
			small = 1
		}
		for name, want := range map[string]uint64{
			"half": x>>1 | (h&1)<<15, "quarter": x >> 2,
			"nibble": x >> 4, "field": x >> 4 & 255,
			"total": (x + y) & 65535, "wrapped": (x + y) >> 16, "small": small,
		} {
			if got := m.read(name); got != want {
				t.Fatalf("%s(%04x,%04x,%02x) = %04x, want %04x", name, x, y, h, got, want)
			}
		}
	}
}

func TestStartupClearRanges(t *testing.T) {
	for _, n := range []int{1, 144, 160, 255, 256, 257, 513} {
		m := deviceMachine(t, "efm8bb31f64g", fmt.Sprintf(`
 [[djnz51::idata]] volatile unsigned char a[21];
 [[djnz51::xdata]] volatile unsigned char b[%d];
 void main(void){a[0]=b[0];}`, n))
		for i := range m.cpu.IRAM {
			m.cpu.IRAM[i] = 0x55
		}
		for i := range m.cpu.XRAM {
			m.cpu.XRAM[i] = 0x55
		}
		m.start()
		for _, k := range []string{"a", "b"} {
			for i, v := range m.slot(k) {
				if v != 0 {
					t.Fatalf("size %d, %s[%d] = %d", n, k, i, v)
				}
			}
		}
		end := n
		if n == 144 {
			end = 148
		} // IDATA array ends at 0x94.
		if m.cpu.XRAM[end] != 0x55 {
			t.Fatalf("size %d, wrote past XDATA", n)
		}
	}
}

func TestXDATAByteIndexPages(t *testing.T) {
	m := deviceMachine(t, "efm8bb31f64g", `
 [[djnz51::xdata]] volatile unsigned char a[256], b[256], c[257];
 volatile unsigned char index, value;
 void main(void){
   unsigned char i=index;
   b[i]=a[i];
   c[(unsigned)i+1]=b[i];
   value=c[(unsigned)i+1];
 }`)
	for _, i := range []int{0, 1, 127, 254, 255} {
		m.start()
		m.write("index", uint64(i))
		v := byte(i ^ 0x5a)
		m.slot("a")[i] = v
		m.until("@halt")
		if m.slot("b")[i] != v || m.slot("c")[i+1] != v || m.read("value") != uint64(v) {
			t.Fatalf("incorrect page at index %d", i)
		}
	}
}
