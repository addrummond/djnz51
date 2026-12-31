package mcs51

import (
	"fmt"
	"os"
	"testing"
)

func TestPowerOfTwoProducts(t *testing.T) {
	for shift := range 16 {
		factor := 1 << shift
		m := buildTestImage(t, fmt.Sprintf(`
 volatile unsigned input, output;
 void main(void){output=input*%du;}`, factor))
		for j := range 256 {
			x := (j*257 + 19) & 65535
			m.start()
			m.write("input", uint64(x))
			m.until("@halt")
			if got, want := m.read("output"), uint64(x*factor)&65535; got != want {
				t.Fatalf("%d * %d: got %d, want %d", x, factor, got, want)
			}
		}
	}
}

func TestWidePowerProducts(t *testing.T) {
	for _, tc := range []struct {
		typ, suffix string
		width       int
	}{
		{"unsigned __int24", "UL", 24},
		{"unsigned long", "UL", 32},
		{"unsigned long long", "ULL", 64},
	} {
		mask := uint64(1)<<tc.width - 1
		for shift := range tc.width {
			factor := uint64(1) << shift
			m := buildTestImage(t, fmt.Sprintf(`
volatile %[1]s input, output;
void main(void) { output = (%[1]s)%[2]d%[3]s * input; }`, tc.typ, factor, tc.suffix))
			for _, x := range []uint64{0, 1, 127, 255, 256, 65535, 65536, 0x123456789abcdef, mask / 2, mask} {
				m.start()
				m.write("input", x)
				m.until("@halt")
				if got, want := m.read("output"), x*factor&mask; got != want {
					t.Fatalf("%s %#x * %#x: got %#x, want %#x", tc.typ, x, factor, got, want)
				}
			}
		}
	}
}

func TestWideProductInputs(t *testing.T) {
	m := buildTestImage(t, `
volatile unsigned long input, shared, narrow, octet, other;
volatile unsigned word, truncated, discarded;
volatile unsigned char sample;
void main(void) {
    unsigned long x = input;
    narrow = (unsigned long)word * 512UL;
    octet = 256UL * sample;
    shared = x * 4096UL + x;
    truncated = x * 512UL;
    discarded = x * 65536UL;
    other = x * 0x10004UL;
}`)
	for j := range uint64(256) {
		x := (j*0x1020305 + 0xffff) & 0xffffffff
		m.start()
		m.write("input", x)
		m.write("sample", j)
		m.write("word", x)
		m.write("discarded", 0xffff)
		m.until("@halt")
		for name, want := range map[string]uint64{
			"narrow": (x & 65535) * 512, "octet": j * 256,
			"shared": x * 4097, "truncated": x * 512 & 65535,
			"discarded": 0, "other": x * 0x10004,
		} {
			if got := m.read(name); got != want&0xffffffff {
				t.Fatalf("%s(%#x): got %#x, want %#x", name, x, got, want&0xffffffff)
			}
		}
	}
}

func TestSectorOffset(t *testing.T) {
	src, err := os.ReadFile("../../benchmarks/sector_offset.c")
	if err != nil {
		t.Fatal(err)
	}
	m := buildTestImage(t, string(src))
	for _, sector := range []uint64{0, 1, 255, 256, 65535, 65536, 0x7fffff, 0x800000, 0xffffffff} {
		for offset := range uint64(1024) {
			m.start()
			m.write("sector", sector)
			m.write("offset", offset)
			m.until("@halt")
			if got, want := m.read("address"), (sector*512+offset%512)&0xffffffff; got != want {
				t.Fatalf("sector %#x offset %d: got %#x, want %#x", sector, offset, got, want)
			}
		}
	}
}

func TestJPEGBlockOffset(t *testing.T) {
	src, err := os.ReadFile("../../benchmarks/jpeg_block.c")
	if err != nil {
		t.Fatal(err)
	}
	m := buildTestImage(t, string(src))
	if size := len(m.out.Image); size > 80 {
		t.Errorf("JPEG block offset uses %d bytes, want at most 80", size)
	}
	for _, stride := range []uint64{8, 320, 1024, 65528} {
		for row := range uint64(256) {
			column := row % (stride / 8)
			m.start()
			m.write("stride", stride)
			m.write("row", row)
			m.write("column", column)
			m.until("@halt")
			want := ((row*stride + column) * 8) & 65535
			if got := m.read("offset"); got != want {
				t.Fatalf("stride %d row %d column %d: got %d, want %d", stride, row, column, got, want)
			}
		}
	}
}

func TestWordProductOperands(t *testing.T) {
	m := buildTestImage(t, `
 volatile unsigned input, shared, other, narrow, pair;
 volatile unsigned char sample;
 volatile int signedResult;
 void main(void) {
     unsigned x = input;
     unsigned char y = sample;
     shared = 8u * x + x;
     other = 0x104u * input;
     narrow = 512u * y;
     pair = y * 16u;
     signedResult = ((int)y - 128) * 8;
 }`)
	for y := range uint64(256) {
		x := (y*511 + 7) & 65535
		m.start()
		m.write("input", x)
		m.write("sample", y)
		m.until("@halt")
		for name, want := range map[string]uint64{
			"shared": x * 9, "other": x * 260, "narrow": y * 512,
			"pair": y * 16, "signedResult": (y - 128) * 8,
		} {
			if got := m.read(name); got != want&65535 {
				t.Fatalf("%s for %d, %d: got %d, want %d", name, x, y, got, want&65535)
			}
		}
	}
}
