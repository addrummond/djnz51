package mcs51

import (
	"bytes"
	"fmt"
	"testing"
)

// Model a register that supplies a fresh byte on every read, even after
// a write. A duplicate fetch changes both the trace and the next sample.
type streamBus struct {
	addr, next byte
	trace      []byte
}

func (b *streamBus) ReadSFR(a, v byte) byte {
	if a == b.addr {
		v = b.next
		b.next += 73
		b.trace = append(b.trace, 'r', v)
	}
	return v
}

func (b *streamBus) WriteSFR(a, old, v byte) {
	if a == b.addr {
		b.trace = append(b.trace, 'w', v)
	}
	if a == 0xd4 {
		b.trace = append(b.trace, 'o', v)
	}
}

func TestRobustVolatileTrace(t *testing.T) {
	truth := func(v bool) byte {
		if v {
			return 1
		}
		return 0
	}
	choose := func(v byte, read func() byte) byte {
		if v != 0 {
			return read()
		}
		return 42
	}
	uses := []struct {
		format string
		result func(byte, func() byte) byte
	}{
		{"%s", func(v byte, read func() byte) byte { return v }},
		{"%s ? reg : 42", choose},
		{"(%s, reg)", func(v byte, read func() byte) byte { return read() }},
		{"twice(%s)", func(v byte, read func() byte) byte { return v + v }},
		{"%s && reg", func(v byte, read func() byte) byte { return truth(v != 0 && read() != 0) }},
		{"%s || reg", func(v byte, read func() byte) byte { return truth(v != 0 || read() != 0) }},
		{"%s * 0", func(v byte, read func() byte) byte { return 0 }},
		{"%s & 1 ? reg : 42", func(v byte, read func() byte) byte { return choose(v&1, read) }},
	}

	// Each expression reads once and writes once. The postfix forms
	// yield the original sample. All further reads are sequenced.
	for _, op := range []struct {
		expr    string
		store   func(byte) byte
		postfix bool
	}{
		{"++reg", func(x byte) byte { return x + 1 }, false},
		{"reg++", func(x byte) byte { return x + 1 }, true},
		{"--reg", func(x byte) byte { return x - 1 }, false},
		{"reg--", func(x byte) byte { return x - 1 }, true},
		{"reg^=128", func(x byte) byte { return x ^ 128 }, false},
		{"reg|=4", func(x byte) byte { return x | 4 }, false},
		{"reg&=254", func(x byte) byte { return x & 254 }, false},
		{"reg*=3", func(x byte) byte { return x * 3 }, false},
		{"reg/=7", func(x byte) byte { return x / 7 }, false},
		{"reg%=7", func(x byte) byte { return x % 7 }, false},
		{"reg<<=1", func(x byte) byte { return x << 1 }, false},
		{"reg>>=1", func(x byte) byte { return x >> 1 }, false},
		{"reg=reg+1", func(x byte) byte { return x + 1 }, false},
		{"reg=reg^128", func(x byte) byte { return x ^ 128 }, false},
	} {
		for _, addr := range []byte{0xa4, 0x88} {
			for _, use := range uses {
				expr := fmt.Sprintf(use.format, "("+op.expr+")")
				t.Run(fmt.Sprintf("%02x/%s", addr, expr), func(t *testing.T) {
					m := buildTestImage(t, fmt.Sprintf(`
 [[djnz51::sfr(%#x)]] volatile unsigned char reg;
 [[djnz51::sfr(0xd4)]] volatile unsigned char out;
 unsigned char twice(unsigned char x){return x+x;}
 void main(void){unsigned char x=%s;out=x;}`, addr, expr))
					for x := range 256 {
						v := byte(x)
						b := &streamBus{addr: addr, next: v}
						m.cpu.Bus = b
						m.start()
						m.until("@halt")
						w := op.store(v)
						y := w
						if op.postfix {
							y = v
						}
						want := []byte{'r', v, 'w', w}
						y = use.result(y, func() byte {
							next := v + 73
							want = append(want, 'r', next)
							return next
						})
						want = append(want, 'o', y)
						if !bytes.Equal(b.trace, want) {
							t.Fatalf("%s: got %x want %x\n%s", expr, b.trace, want, m.out.Listing)
						}
					}
				})
			}
		}
	}
}
