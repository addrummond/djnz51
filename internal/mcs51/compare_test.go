package mcs51

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestWindowFlags(t *testing.T) {
	m := buildTestImage(t, benchmarkSource(t, "window_flags.c"))
	for _, limits := range [][2]int16{{-32768, 32767}, {-257, 256}, {0, 0}, {1, -1}} {
		lo, hi := limits[0], limits[1]
		for bits := range 1 << 16 {
			x := int16(bits)
			m.start()
			m.write("reading", uint64(bits))
			m.write("low", uint64(lo))
			m.write("high", uint64(hi))
			m.until("@halt")
			below, above := m.read("below"), m.read("above")
			if below > 1 || above > 1 || (below == 1) != (x < lo) || (above == 1) != (x >= hi) {
				t.Fatalf("%d with limits %d, %d: below=%d above=%d", x, lo, hi, below, above)
			}
		}
	}
}

func TestStoredUnsignedOrder(t *testing.T) {
	m := buildTestImage(t, `
	volatile unsigned long long sample, limit;
	volatile int positive, zero, lower, upper, bounded, wrapped;
	void main(void) {
		positive = sample > 0;
		zero = sample < 1;
		lower = sample <= limit;
		upper = sample > limit;
		bounded = sample <= 0xffffffffffffffffULL;
		wrapped = sample > 0xffffffffffffffffULL;
	}`)
	values := []uint64{0, 1, 255, 256, 65535, 65536, 1<<32 - 1, 1 << 32, 1<<63 - 1, 1 << 63, ^uint64(0)}
	for _, x := range values {
		for _, y := range values {
			m.start()
			m.write("sample", x)
			m.write("limit", y)
			m.until("@halt")
			for name, want := range map[string]bool{
				"positive": x > 0, "zero": x == 0, "lower": x <= y,
				"upper": x > y, "bounded": true, "wrapped": false,
			} {
				if got := m.read(name); got > 1 || (got == 1) != want {
					t.Fatalf("%s(%#x, %#x): got %d, want %t", name, x, y, got, want)
				}
			}
		}
	}
}

func TestFrameTag(t *testing.T) {
	m := buildTestImage(t, benchmarkSource(t, "frame_tag.c"))
	for _, base := range []uint64{0x46524d31, 0xffffffff, 0} {
		for bit := range 33 {
			x := base ^ (uint64(1) << bit & 0xffffffff)
			want := uint64(2)
			switch x {
			case 0x46524d31:
				want = 1
			case 0xffffffff:
				want = 0
			}
			m.start()
			m.write("tag", x)
			m.write("kind", 99)
			m.until("@halt")
			if got := m.read("kind"); got != want {
				t.Fatalf("tag %#x: got %d, want %d", x, got, want)
			}
		}
	}
}

func TestWideEquality(t *testing.T) {
	m := buildTestImage(t, `
	volatile unsigned long long left, right;
	volatile unsigned int same, different, sparse;
	void main(void) {
		same = left == right;
		different = left != right++;
		sparse = 0x1200000034000056ULL != left;
	}`)
	for _, x := range []uint64{0, 0x1200000034000056, ^uint64(0)} {
		for bit := range 65 {
			y := x ^ (uint64(1) << bit)
			m.start()
			m.write("left", y)
			m.write("right", x)
			m.until("@halt")
			for name, truth := range map[string]bool{
				"same": x == y, "different": x != y, "sparse": y != 0x1200000034000056,
			} {
				want := uint64(0)
				if truth {
					want = 1
				}
				if got := m.read(name); got != want {
					t.Fatalf("%s(%#x, %#x): got %d, want %d", name, y, x, got, want)
				}
			}
			if got := m.read("right"); got != x+1 {
				t.Fatalf("volatile increment: got %#x, want %#x", got, x+1)
			}
		}
	}
}

func TestLiteralComparisonLanes(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response;
	volatile unsigned long word;
	void main() {
		for (;;) {
			if (command == 3) { for (;;) {} }
			word = (unsigned long)sample << 16;
			if (0x10000UL == word) response = 1;
			else if (word == 0) response = 2;
			else if (word != 0xff0000UL) response = 3;
			else response = 4;
		}
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Listing, "XRLI [0]") {
		t.Fatal(out.Listing)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 254, 255}, []byte{2, 1, 3, 3, 4})
}

func TestOrderedLiteralBoundaries(t *testing.T) {
	const src = `
	volatile unsigned char command,sample,response;
	volatile long s;
	volatile unsigned int u;
	void main(){while(1){
		if(command==3){while(1){}}
		s=(long)((unsigned long)sample<<24);
		u=(unsigned int)sample<<8;
		response=(s>=-16777216L)+2*(s<=0L)+4*(s>16777215L)+8*(u<0x8000U)
			+16*(u>0U)+32*(u<=65535U)+64*(s<2147483647L)+128*(u>=0U);
	}}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var in, want [256]byte
	for k := range in {
		in[k] = byte(k)
		s := int32(k) << 24
		want[k] = 224
		if s >= -16777216 {
			want[k]++
		}
		if s <= 0 {
			want[k] += 2
		}
		if s > 16777215 {
			want[k] += 4
		}
		if k < 128 {
			want[k] += 8
		}
		if k > 0 {
			want[k] += 16
		}
	}
	runStorage(t, src, out, in[:], want[:])
}

func TestPromotedSumBranch(t *testing.T) {
	const src = `
    volatile unsigned char command,sample,response;
    unsigned char above(unsigned char x, unsigned char y) {
        if (x > y + 2) return 11;
        return 22;
    }
    void main(void) {
        for (;;) {
            if (command == 3) for (;;) {}
            response=above(255,sample);
        }
    }`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	var in, want [256]byte
	for j := range in {
		in[j] = byte(j)
		want[j] = 22
		if j+2 < 255 {
			want[j] = 11
		}
	}
	runStorage(t, src, out, in[:], want[:])
}

func TestWordComparisonRetainsVolatility(t *testing.T) {
	f := ir.Func{Temps: []ir.Type{ir.Uint, ir.Uint, ir.Int}}
	expr := []ir.Inst{
		{Op: ir.OpLoad, Name: "x", Dst: 0},
		{Op: ir.OpConst, Value: 256, Dst: 1},
		{Op: ir.OpLt, X: 0, Y: 1, Dst: 2},
	}
	for _, v := range []bool{true, false} {
		vol := map[string]bool{"x": v}
		emit := wordImmediate(f, expr, ir.Inst{Op: ir.OpJz, X: 2}, vol, 0)
		// The selector's scratch map can change before a cached emitter runs.
		vol["x"] = !v
		var a Asm
		emit(&a, map[string]int{"x": 32}, func(int) string { return "end" })
		low := false
		for _, n := range a.nodes {
			if n.op == opMOVAD && n.args[0] == 32 {
				low = true
			}
		}
		if low != v {
			t.Fatalf("volatile %v: low byte read %v", v, low)
		}
	}
}
