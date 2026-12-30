package sim_test

import (
	"testing"

	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/sim"
)

type alarm struct {
	value           byte
	fired, returned bool
}

func (d *alarm) Reset()                                 { *d = alarm{value: 7} }
func (d *alarm) Owns(a byte) bool                       { return a == 0x99 }
func (d *alarm) XPage() byte                            { return 0 }
func (d *alarm) Peek(a byte) byte                       { return d.value }
func (d *alarm) Poke(a, v byte)                         { d.value = v }
func (d *alarm) Read(a byte) byte                       { return d.value }
func (d *alarm) Write(a, v byte) bool                   { d.value = v; return false }
func (d *alarm) Pending(ie, ip byte) (byte, byte, bool) { return 255, 5, !d.fired }
func (d *alarm) Ack(v byte)                             { d.fired = v == 255 }
func (d *alarm) RETI()                                  { d.returned = true }
func (d *alarm) Advance(now uint64) uint64 {
	if now < 100 {
		return 100
	}
	return 0
}

func TestCustomDevice(t *testing.T) {
	const handler = 3 + 8*255
	// Enable interrupts, then idle. The handler increments a device register.
	hex, err := (ihex.Image{0: 0x75, 1: 0xa8, 2: 128, 3: 0, 4: 0x80, 5: 0xfe, handler: 5, handler + 1: 0x99, handler + 2: 0x32}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	d := new(alarm)
	m, err := sim.NewWithDevice("classic", hex, d)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Run(50, nil); err != nil || m.Sleep() == 0 || m.Next() != 100 || m.Ticks() != 50 {
		t.Fatal(m, err)
	}
	if err = m.Run(150, nil); err != nil || m.Interrupts[255] != 1 || !d.returned || m.SFR(0x99) != 8 {
		t.Fatal(m, err, d)
	}
	m.WriteSFR(0x99, 8, 42)
	if m.ReadSFR(0x99, 0) != 42 {
		t.Fatal("device access")
	}
	m.Reset()
	if m.SFR(0x99) != 7 || m.Interrupts[255] != 0 || d.returned {
		t.Fatal("reset", m, d)
	}
}
