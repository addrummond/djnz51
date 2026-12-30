package c2pio

import (
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/c2wire"
)

type trace struct {
	drive, level bool
	edges        []byte
	samples      []bool
}

func (t *trace) Drive(v bool) error { t.drive, t.level = true, v; return nil }
func (t *trace) Release() error     { t.drive = false; return nil }
func (t *trace) Pulse() error {
	v := byte('Z')
	if t.drive {
		v = '0'
		if t.level {
			v = '1'
		}
	}
	t.edges = append(t.edges, v)
	return nil
}
func (t *trace) Sample() (bool, error) { v := t.samples[0]; t.samples = t.samples[1:]; return v, nil }
func (t *trace) Reset() error          { panic("unexpected reset") }

// Execute the instruction words loaded on the Pico, including side-set
// delays and branch conditions. Compare edges to the independent Go bus.
func execute(t *testing.T, cmd uint32, p *trace, lowTicks int) uint32 {
	var x, y, isr uint32
	pc, ticks, lowAt, rise := 0, 0, -1, -1
	osr := cmd
	for steps := 0; steps < 25000; steps++ {
		w := Program[pc]
		pc++
		if w&0x1000 == 0 {
			if lowAt < 0 {
				lowAt = ticks
				p.Pulse()
			}
		} else if lowAt >= 0 {
			if ticks-lowAt != lowTicks {
				t.Fatalf("low=%d", ticks-lowAt)
			}
			lowAt, rise = -1, ticks
		}
		op, arg := w>>13, w&255
		a, b := arg>>5, arg&31
		sample := func() bool {
			if p.drive || lowAt >= 0 || ticks-rise < 4 {
				t.Fatal("unsafe sampling")
			}
			v, _ := p.Sample()
			return v
		}
		switch op {
		case 0:
			take := false
			switch a {
			case 0:
				take = true
			case 1:
				take = x == 0
			case 2:
				take = x != 0
				x--
			case 3:
				take = y == 0
			case 4:
				take = y != 0
				y--
			case 6:
				take = sample()
			default:
				t.Fatalf("jmp %#x", w)
			}
			if take {
				pc = int(b)
			}
		case 2:
			if arg != 1 {
				t.Fatal(w)
			}
			isr >>= 1
			if sample() {
				isr |= 1 << 31
			}
		case 3:
			v := osr & (1<<b - 1)
			osr >>= b
			switch a {
			case 0:
				p.level = v != 0
			case 1:
				x = v
			case 2:
				y = v
			default:
				t.Fatal(w)
			}
		case 4:
			if lowAt >= 0 || p.drive {
				t.Fatal("unsafe stall")
			}
			if arg == 0x20 {
				return isr
			}
			if arg != 0xa0 {
				t.Fatal(w)
			}
		case 5:
			if arg == 0xcb {
				isr = ^uint32(0)
			} else if arg != 0x42 {
				t.Fatal(w)
			}
		case 7:
			if a != 4 || lowAt >= 0 {
				t.Fatal(w)
			}
			p.drive = b != 0
		default:
			t.Fatal(w)
		}
		ticks += 1 + int(w>>8&15)
	}
	t.Fatal("hung PIO")
	return 0
}
func TestFrames(t *testing.T) {
	for op := range byte(4) {
		for i := range 256 {
			for _, delay := range []int{0, 1, 9} {
				var samples []bool
				if op < 2 {
					samples = append(make([]bool, delay), true)
				}
				if op&1 == 0 {
					for j := range 8 {
						samples = append(samples, i&(1<<j) != 0)
					}
				}
				goPins, pio := &trace{samples: samples}, &trace{samples: samples}
				bus := c2wire.Bus{Pins: goPins}
				want, err := bus.Frame(op, byte(i))
				got := execute(t, Command(op, byte(i)), pio, 8)
				if err != nil || got != uint32(want)<<24 || string(goPins.edges) != string(pio.edges) || len(pio.samples) != 0 {
					t.Fatalf("op=%d i=%d delay=%d got=%08x want=%02x %s vs %s: %v", op, i, delay, got, want, pio.edges, goPins.edges, err)
				}
			}
		}
	}
}
func TestTimeoutAndPulses(t *testing.T) {
	for _, cycles := range []uint32{8, 400} {
		p := new(trace)
		if execute(t, Pulse(cycles), p, int(cycles)) != 0 || string(p.edges) != "Z" {
			t.Fatal(p)
		}
	}
	p := &trace{samples: make([]bool, 4096)}
	if execute(t, Command(0, 0), p, 8) != ^uint32(0) || string(p.edges) != "Z0000"+strings.Repeat("Z", 4096) {
		t.Fatal("unbounded wait")
	}
}
