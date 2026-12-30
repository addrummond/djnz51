package sim

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/mcs51"
)

const pressureSource = `
volatile unsigned char ticks, answer, low, high;
volatile unsigned char pad[%d];

unsigned int leaf(unsigned int a, unsigned int b) {
    unsigned int t = a + b;
    return (t ^ 0x5aa5u) + (a - b);
}
unsigned int left(unsigned int x) {
    unsigned int a = leaf(x, x ^ 0xa517u);
    return a ^ leaf(a, x);
}
unsigned int right(unsigned int x) {
    unsigned int b = leaf(x + 257u, x);
    return b + leaf(x, b);
}
unsigned int scramble(unsigned int x) {
    return (x + 333u) * 37u;
}
void timer(void) {
    unsigned int x = ticks;
    unsigned int y = scramble(x);
    answer = y ^ (scramble(y) >> 8);
    ++ticks;
}
void main(void) {
    unsigned int x = 0xff80u;
    while (1) {
        unsigned int a = left(x);
        unsigned int b = right(a);
        x = (x + b) ^ a;
        pad[0] = x;
        low = pad[0];
        high = x >> 8;
    }
}
`

func TestPreemptLiveFrames(t *testing.T) {
	for _, tc := range []struct {
		size int
		hot  bool
	}{{1, false}, {70, false}, {1, true}, {70, true}} {
		size := tc.size
		t.Run(fmt.Sprintf("pad=%d/hot=%t", size, tc.hot), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "frames.c")
			src := fmt.Sprintf(pressureSource, size)
			if tc.hot {
				src = strings.Replace(src, "void timer(void) {", `volatile unsigned int saved;
volatile unsigned char scaled;
[[djnz51::hot]] void timer(void) {`, 1)
				src = strings.Replace(src, "++ticks;", "saved=y; scaled=saved>>3; ++ticks;", 1)
			}
			if err := os.WriteFile(path, []byte(src), 0600); err != nil {
				t.Fatal(err)
			}
			out, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Interrupts: map[int]string{1: "timer"}})
			if err != nil {
				t.Fatal(err)
			}
			m := out.Map
			if tc.hot && (m.Speed == nil || len(m.Speed.Sites) != 1 || m.Speed.Sites[0].Function != "timer") {
				t.Fatalf("missing hot interrupt shift: %+v", m.Speed)
			}
			t.Logf("frames %v bases %v stack %d+%d RAM %d", m.Frames, m.FrameBase, m.StackBase, m.Stack, m.RAM)
			if min(m.FrameBase["left"]+m.Frames["left"], m.FrameBase["right"]+m.Frames["right"]) <= max(m.FrameBase["left"], m.FrameBase["right"]) {
				t.Fatal("expected overlapping sibling frames")
			}
			if (size > 1) != (m.StackBase >= 128) {
				t.Fatal("unexpected stack placement")
			}
			cpu := newCPU(out.Image)
			if tc.hot {
				for j := range cpu.IRAM {
					cpu.IRAM[j] = byte(j*37 + 91)
				}
				cpu.Reset()
			}
			checkPressure(t, irqCPU{t: t, m: m, cpu: cpu}, tc.hot)
		})
	}
}

func checkPressure(t *testing.T, c irqCPU, hot bool) {
	m := c.m
	base := max(m.StackBase, m.RAM)
	guard := c.ram(base + m.Stack)
	leaf := func(a, b uint16) uint16 { return ((a + b) ^ 0x5aa5) + (a - b) }
	scramble := func(x uint16) uint16 { return (x + 333) * 37 }
	x := uint16(0xff80)
	c.stopAt(m.Code["left"])
	frames := func() []byte {
		return bytes.Clone(c.cpu.IRAM[m.FrameBase["main"]:m.Interrupts[0].FrameBase])
	}
	seen := map[int]bool{}
	// Stop inside each of the four calls. In the second call the
	// sibling must retain its first result. Throughout right(),
	// main must also retain the value returned by left().
	const steps = 32
	for n := 0; n < 4*steps; n++ {
		call, offset := n/steps, n%steps
		if call >= 2 {
			c.stopAt(m.Code["right"])
		}
		if call%2 != 0 {
			c.stopAt(m.Code["leaf"])
		}
		c.stopAt(m.Code["leaf"])
		if offset > 0 {
			c.step(offset)
		}
		c.write(0x88, 0x20)
		c.stopAt(0x0b)
		top := int(c.sfr(sp))
		resume := int(c.ram(top))<<8 | int(c.ram(top-1))
		seen[resume] = true
		before := c.registers()
		suspended := frames()
		c.stopAt(m.Code["scramble"])
		peak := int(c.sfr(sp))
		if peak != top+len(m.Interrupts[0].Saved)+4 || peak >= base+m.Stack {
			t.Fatalf("step %d: stack peak %d from %d", n, peak, top)
		}
		c.stopAt(resume)
		if after := c.registers(); before != after {
			t.Fatalf("step %d PC %04x changed registers %x to %x", n, resume, before, after)
		}
		if int(c.sfr(sp)) != top-2 {
			t.Fatal("unbalanced stack")
		}
		if after := frames(); !bytes.Equal(suspended, after) {
			t.Fatalf("call %d offset %d: foreground frames changed from %x to %x", call, offset, suspended, after)
		}
		if c.ram(base+m.Stack) != guard {
			t.Fatal("stack guard overwritten")
		}
		c.check("ticks", byte(n+1))
		y := scramble(uint16(n))
		c.check("answer", byte(y^(scramble(y)>>8)))
		if hot {
			c.check("scaled", byte(y>>3))
		}
		c.stopAt(m.Code["left"])
		a := leaf(x, x^0xa517)
		a ^= leaf(a, x)
		b := leaf(a+257, a)
		b += leaf(a, b)
		x = (x + b) ^ a
		c.check("low", byte(x))
		c.check("high", byte(x>>8))
	}
	t.Logf("%d distinct interrupted PCs", len(seen))
	if len(seen) < 24 {
		t.Fatalf("only %d distinct interrupted PCs", len(seen))
	}
}
