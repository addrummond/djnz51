package mcs51

import (
	"strings"
	"testing"
)

func TestTruncatedDouble(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 void main(void) { for (;;) {
    if (command == 3) for (;;) {}
    unsigned char x = sample;
    response = (x & 1) ? 2 * x : x * 258u;
 } }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Listing, "MULAB") {
		t.Fatal(out.Listing)
	}
	var in, want [256]byte
	for k := range in {
		in[k] = byte(k)
		want[k] = byte(2 * k)
	}
	runStorage(t, src, out, in[:], want[:])
}

func TestIndexedConstantRun(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 unsigned char buf[12];
 void main(void) { for (;;) {
    if (command == 3) for (;;) {}
    unsigned char i = sample & 7;
    buf[i+1] = 11;
    buf[i+2] = 23;
    buf[i+3] = 42;
    if (i & 1) goto last;
    buf[i+3] = 7;
 last:
    buf[i+4] = 91;
    response = buf[i+1] + buf[i+2] + buf[i+3] + buf[i+4];
 } }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.Listing, "INCR [0]") < 2 {
		t.Fatal(out.Listing)
	}
	runStorage(t, src, out, []byte{0, 7, 2, 3}, []byte{132, 167, 132, 167})
}

func TestComparisonBounds(t *testing.T) {
	const src = `
 volatile unsigned char command, sample, response;
 volatile unsigned int word;
 void main(void) { for (;;) {
    if (command == 3) for (;;) {}
    unsigned char x = sample;
    word = (unsigned int)x << 8;
    unsigned char r = 0;
    if (word > 0) r |= 1;
    if (word <= 0) r |= 2;
    if (word < 1) r |= 4;
    if (word >= 1) r |= 8;
    if (x * 2 > 255 - x) r |= 16;
    if (x - 128 < 0) r |= 32;
    _Bool b = x == 128 || x == 255;
    r |= b << 6;
    _Bool c = x ? x : 0;
    response = r | (c << 7);
 } }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var in, want [256]byte
	for k := range in {
		in[k] = byte(k)
		if k == 0 {
			want[k] = 6
		} else {
			want[k] = 137
		}
		if k*2 > 255-k {
			want[k] |= 16
		}
		if k < 128 {
			want[k] |= 32
		}
		if k == 128 || k == 255 {
			want[k] |= 64
		}
	}
	runStorage(t, src, out, in[:], want[:])
}
