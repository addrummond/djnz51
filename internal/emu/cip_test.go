package emu

import (
	"testing"

	"github.com/addrummond/djnz51/internal/target"
)

func TestCIP51(t *testing.T) {
	var c CPU
	c.Target, _ = target.Parse("efm8sb1")
	c.Reset()
	// JZ with displacement zero has the same successor in both cases.
	copy(c.Code[:], []byte{0x60, 0, 0x04, 0x60, 0, 0x78, 2, 0xd8, 0xfe, 0x84, 0xa5, 0x80, 0})
	for i, want := range []uint64{3, 1, 2, 2, 3, 2, 8, 1, 3} {
		before := c.Cycles
		if err := c.Step(); err != nil || c.Cycles-before != want {
			t.Fatalf("step %d got %d clocks, want %d: %v", i, c.Cycles-before, want, err)
		}
	}
	c.Reset()
	c.Code[0] = 0xe2
	c.XRAM[0] = 42
	if err := c.Step(); err != nil || c.Direct(acc) != 42 || c.Cycles != 3 {
		t.Fatal("MOVX @R0", err)
	}
	c.Target, _ = target.Parse("efm8sb10f2g")
	c.Reset()
	if err := c.Step(); err == nil || c.PC != 0 || c.Cycles != 0 {
		t.Fatal("missing XDATA", err)
	}
}

func TestSFRPages(t *testing.T) {
	var c CPU
	c.Target, _ = target.Parse("efm8sb1")
	c.Reset()
	if c.Direct(0xa9) != 0x82 || c.Direct(0xb0) != 0 || c.Direct(0x81) != 7 {
		t.Fatal("device reset")
	}
	c.SetDirect(0x99, 0x55)
	c.SetDirect(tcon, 0x20)
	c.SetDirect(0xa7, 15)
	if c.Direct(0x99) != 0 {
		t.Fatal("P0DRV aliases SBUF0")
	}
	c.SetDirect(0x99, 0xaa)
	c.SetDirect(ie, 0x82)
	if err := c.Step(); err != nil || c.PC != 11 || c.Direct(0xa7) != 15 || c.Direct(sp) != 9 {
		t.Fatal("interrupt on alternate page", err)
	}
	c.SetDirect(0xa7, 0)
	if c.Direct(0x99) != 0x55 || c.Direct(tcon) != 0 {
		t.Fatal("page zero")
	}
	c.Reset()
	c.SetDirect(0xa7, 15)
	if c.Direct(0x99) != 0 {
		t.Fatal("alternate page reset")
	}
}

func TestPagedCIP51(t *testing.T) {
	for _, name := range []string{"efm8lb1", "efm8ub1"} {
		var c CPU
		c.Target, _ = target.Parse(name)
		c.Reset()
		c.SetDirect(0xf2, 0x55) // P1MDIN
		c.SetDirect(0xa7, 0x10)
		c.SetDirect(0xf2, 2) // IPH gives timer 0 priority over INT0.
		c.SetDirect(0xa7, 0x20)
		if c.Direct(0xf2) != 0x55 {
			t.Fatal(name, "page alias")
		}
		c.SetDirect(ie, 0x83)
		c.SetDirect(tcon, 0x23)
		c.Code[11] = 0x32
		if err := c.Step(); err != nil || c.PC != 11 || c.Direct(0xa7) != 0 {
			t.Fatal(name, err, c.PC, c.Direct(0xa7))
		}
		c.SetDirect(0xa7, 0x10)
		c.SetDirect(c.Target.PagedFamily().PageControl, 0x11)
		if c.Direct(0xd7) != 0x20 {
			t.Fatal(name, "missing page stack")
		}
		if err := c.Step(); err != nil || c.Direct(0xa7) != 0x20 {
			t.Fatal(name, err, "RETI page")
		}
		c.Reset()
		c.SetDirect(0xe7, 1)
		c.IRAM[0] = 5
		c.Code[0] = 0xe2
		c.XRAM[261] = 123
		if err := c.Step(); err != nil || c.Direct(acc) != 123 {
			t.Fatal(name, err, "MOVX page")
		}
	}
}

func TestUB2PagesAndMOVX(t *testing.T) {
	var c CPU
	c.Target, _ = target.Parse("efm8ub2")
	if c.Target.SupportsVector(17) || !c.Target.SupportsVector(20) || c.Target.PriorityLevels() != 2 {
		t.Fatal(c.Target)
	}
	c.Reset()
	c.SetDirect(0xe4, 1)
	c.SetDirect(0xbf, 15)
	c.SetDirect(0xe4, 2)
	c.SetDirect(0xaa, 7)
	c.SetDirect(0, 0xf3)
	c.XRAM[0x7f3] = 99
	c.Code[0] = 0xe2
	steps(t, &c, 1)
	if c.Direct(0xe0) != 99 || c.Direct(0xe4) != 2 {
		t.Fatal("page F or MOVX @R0")
	}
	c.SetDirect(0xbf, 0)
	if c.Direct(0xe4) != 1 || c.Direct(0xaa) != 7 {
		t.Fatal("page zero or shared EMI0CN")
	}
}
