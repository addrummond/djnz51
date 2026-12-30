package model

import (
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/target"
)

func TestSB1Serial(t *testing.T) {
	c := new(emu.CPU)
	c.Target, _ = target.Parse("efm8sb1")
	c.Reset()
	var clock Clock
	clock.Reset(&c.SFR)
	var got []byte
	clock.Transmit = func(b byte) { got = append(got, b) }
	c.SetDirect(0x89, 0x20)
	c.SetDirect(0x8e, 8)
	c.SetDirect(0x8b, 150)
	c.SetDirect(0x8d, 150)
	c.SetDirect(0x98, 0x50)
	clock.QueueInput('z')
	clock.Write(0x99, 'A', 0)
	clock.Advance(5000)
	c.SetDirect(0x88, 64)
	clock.Advance(18*106 - 1)
	if len(got) != 0 || c.Direct(0x98)&3 != 0 {
		t.Fatal("early completion")
	}
	clock.Advance(1)
	if string(got) != "A" || c.Direct(0x98)&3 != 2 {
		t.Fatal("TI")
	}
	c.SetDirect(0xa8, 0x90)
	if err := c.Step(); err != nil || !c.Interrupt || c.PC != 0x23 || c.Direct(0x98)&2 == 0 {
		t.Fatal("serial interrupt", err)
	}
	c.SetDirect(0x98, 0x50)
	clock.Write(0x99, 'B', 0)
	clock.Advance(2 * 106)
	if c.Direct(0x98)&3 != 1 || c.Direct(0x99) != 'z' {
		t.Fatal("receive")
	}
	clock.Advance(18*106 - 1)
	if len(got) != 1 {
		t.Fatal("missing stop bit")
	}
	clock.Advance(1)
	if string(got) != "AB" || c.Direct(0x99) != 'z' {
		t.Fatal("separate RX/TX")
	}
}

func TestSB1Timer2(t *testing.T) {
	c := new(emu.CPU)
	c.Target, _ = target.Parse("efm8sb1")
	c.Reset()
	var clock Clock
	clock.Reset(&c.SFR)
	c.SetDirect(0xa8, 0xa0)
	c.SetDirect(0xc8, 4)
	c.SetDirect(0xca, 0x34)
	c.SetDirect(0xcb, 0x12)
	c.SetDirect(0xcc, 0xfe)
	c.SetDirect(0xcd, 0xff)
	clock.Advance(23)
	if c.Direct(0xc8) != 4 {
		t.Fatal("early overflow")
	}
	clock.Advance(13)
	if c.Direct(0xcc) != 0x35 || c.Direct(0xcd) != 0x12 {
		t.Fatal("reload")
	}
	if err := c.Step(); err != nil || !c.Interrupt || c.PC != 0x2b || c.Direct(0xc8)&128 == 0 {
		t.Fatal("timer 2 interrupt", err)
	}
}
