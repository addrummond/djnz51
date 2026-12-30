package mcs51

import (
	"os"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
)

// Each rule includes its own barrier. The comparison ends at a symbol
// because the shortened sequence changes the exit PC.
func TestRobustPeepholes(t *testing.T) {
	for _, rule := range []string{"carry", "division", "page"} {
		t.Run(rule, func(t *testing.T) {
			build := func(opt, barrier bool) (*emu.CPU, uint16) {
				a := Asm{extended: true}
				switch rule {
				case "carry":
					a.emit(opCLR)
					a.emit(opMOVAR, 5)
					if barrier {
						a.emit(opRRC)
					}
					a.emit(opADDCR, 6)
				case "division":
					a.emit(opMOVAR, 5)
					a.emit(opMOVDI, 0xf0, 7)
					a.emit(opDIVAB)
					if barrier {
						a.emit(opMOVRA, 5)
					} else {
						a.emit(opMOVRA, 6)
					}
					a.emit(opMOVAR, 5)
					a.emit(opMOVDI, 0xf0, 7)
					a.emit(opDIVAB)
				case "page":
					a.emit(opMOVDPTR, 255)
					a.emit(opMOVXAtDPTRA)
					if barrier {
						a.emit(opMOVDI, 0x83, 2)
					}
					a.emit(opMOVDPTR, 256)
					a.emit(opMOVXAAtDPTR)
				}
				a.Label("exit")
				if opt {
					peephole(&a)
				}
				image, labels, _, err := a.Build()
				if err != nil {
					t.Fatal(err)
				}
				return atomicCPU(Output{Image: image}), uint16(labels["exit"])
			}
			a, endA := build(false, false)
			b, endB := build(true, false)
			if endB >= endA {
				t.Fatal("rewrite did not fire")
			}
			_, long := build(false, true)
			_, blocked := build(true, true)
			if blocked != long {
				t.Fatal("barrier ignored")
			}
			run := func(c *emu.CPU, end uint16, x, y, cy byte) {
				c.Reset()
				c.IRAM = [256]byte{}
				bank := x & 24
				c.SetDirect(0xd0, bank|cy<<7)
				c.IRAM[bank+5] = x
				c.IRAM[bank+6] = y
				c.SetDirect(0xe0, x)
				c.XRAM[255] = 0
				c.XRAM[256] = y
				for steps := 0; c.PC != end; steps++ {
					if steps >= 12 {
						t.Fatal("missed exit")
					}
					if err := c.Step(); err != nil {
						t.Fatal(err)
					}
				}
			}
			equal := func() bool {
				return a.IRAM == b.IRAM && a.SFR == b.SFR && a.XRAM[255] == b.XRAM[255] && a.XRAM[256] == b.XRAM[256]
			}
			samples := []byte{0, 1, 7, 15, 16, 31, 127, 128, 254, 255}
			if os.Getenv("DJNZ51_MATRIX") == "full" {
				samples = make([]byte, 256)
				for i := range samples {
					samples[i] = byte(i)
				}
			}
			for _, x := range samples {
				for _, y := range samples {
					for cy := range byte(2) {
						run(a, endA, x, y, cy)
						run(b, endB, x, y, cy)
						want := x + y
						switch rule {
						case "division":
							want = x / 7
							if b.Direct(0xf0) != x%7 {
								t.Fatal("remainder")
							}
						case "page":
							want = y
							if b.XRAM[255] != x {
								t.Fatal("store")
							}
						case "carry":
							if b.Direct(0xd0)>>7 != byte((int(x)+int(y))>>8) {
								t.Fatal("carry mismatch")
							}
						}
						if !equal() || b.Direct(0xe0) != want {
							t.Fatalf("%s mismatch: x=%d y=%d carry=%d got A=%d want %d", rule, x, y, cy, b.Direct(0xe0), want)
						}
					}
				}
			}
			// Delete the optimized final instruction without moving the exit.
			b.Code[endB-1] = 0
			run(a, endA, 11, 3, 0)
			run(b, endB, 11, 3, 0)
			if equal() {
				t.Fatal("bad replacement survived")
			}
		})
	}
}
