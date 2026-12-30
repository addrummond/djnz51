package sim

import (
	"encoding/binary"
	"testing"

	"github.com/addrummond/djnz51/internal/ihex"
)

func machine(t *testing.T, p Pins, code ...byte) *Machine {
	t.Helper()
	image := ihex.Image{0: 0, 0x3b: 0x32}
	for i, b := range code {
		image[uint32(i)] = b
	}
	hex, err := image.Encode()
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewSB1(hex, p)
	if err != nil {
		t.Fatal(err)
	}
	return m
}
func (m *Machine) advanceTest(n int) {
	m.cpu.Cycles += uint64(n)
	m.advance()
}
func TestFirmwareBus(t *testing.T) {
	var ports []byte
	m := machine(t, Pins{Port: func(a, v byte) { ports = append(ports, v) }},
		0x75, 0x90, 3, 0xd2, 0x90, 0xc2, 0x91, // MOV P1,#3, SETB P1.0, CLR P1.1
		0x75, 0xb2, 128, 0x80, 0xfe)
	for range 4 {
		if err := m.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if string(ports) != "\x03\x03\x01" || m.SFR(0xb2)&64 != 0 {
		t.Fatal(ports, m)
	}
	if err := m.Run(100, nil); err != nil || m.SFR(0xb2)&64 == 0 {
		t.Fatal(err, m)
	}
	m.Reset()
	if m.Ticks() != 0 || m.Next() != never || m.PC() != 0 {
		t.Fatal(m)
	}
}
func TestConversions(t *testing.T) {
	n := 0
	m := machine(t, Pins{ADC: func(ch byte) uint16 { return 1024 + uint16(ch) }, Sense: func(ch byte) uint16 { n++; return uint16(2 * n) }})
	m.set(0x97, 17)
	m.set(0xe8, 0x90)
	m.WriteSFR(0xe8, 128, 0x90)
	m.advanceTest(35)
	if m.SFR(0xe8) != 0x90 {
		t.Fatal(m)
	}
	m.advanceTest(1)
	if m.word(0xbd) != 1023 || m.SFR(0xe8) != 0xa0 {
		t.Fatal(m)
	}
	m.set(0xaa, 0x71)
	m.put(0xfd, 4)
	m.set(0xb0, 0x88)
	m.set(0xce, 1)
	m.WriteSFR(0xb0, 0, 0x88)
	m.WriteSFR(0xb5, 0, 64)
	if err := m.Step(); err != nil || n != 4 || m.word(0xed) != 5 || m.SFR(0xb0)&1 == 0 || m.Sleep() != 0 {
		t.Fatal(err, n, m)
	}
}
func TestMaster(t *testing.T) {
	m := machine(t, Pins{Address: func(a byte) bool { return a == 42 }})
	m.set(0xc1, 128)
	m.set(0xc8, 12)
	m.set(0xca, 254)
	m.set(0x8e, 16)
	m.WriteSFR(0xc0, 0, 32)
	m.advanceTest(6)
	if m.SFR(0xc0) != 0xe1 {
		t.Fatal(m)
	}
	m.set(0xc2, 84)
	m.set(0xc0, 0xc0)
	m.WriteSFR(0xc0, 0xc1, 0xc0)
	m.advanceTest(54)
	if m.SFR(0xc0) != 0xc3 {
		t.Fatal(m)
	}
	m.set(0xa8, 0x88)
	m.set(0x88, 128)
	m.set(0xe6, 1)
	m.set(0xf6, 1)
	if err := m.Step(); err != nil || m.PC() != 0x3b || m.Interrupts[7] != 1 {
		t.Fatal(err, m)
	}
	m.set(0xc0, 0)
	if err := m.Step(); err != nil || m.PC() != 0 {
		t.Fatal(err, m)
	}
}
func TestTimersAndAlarm(t *testing.T) {
	m := machine(t, Pins{})
	m.set(0x91, 4)
	m.put(0x94, 65535)
	m.put(0x92, 9)
	m.set(0x88, 64)
	m.set(0x89, 32)
	m.set(0x8d, 8)
	m.set(0x8b, 255)
	m.advanceTest(11)
	m.advanceTest(1)
	if m.word(0x94) != 9 || m.SFR(0x91)&128 == 0 || m.SFR(0x88)&128 == 0 || m.SFR(0x8b) != 8 {
		t.Fatal(m)
	}
	m.WriteSFR(0xac, 0, 8)
	m.WriteSFR(0xad, 0, 128)
	m.WriteSFR(0xac, 0, 4)
	m.WriteSFR(0xad, 0, 0x9a)
	m.set(0xb5, 0x84)
	m.WriteSFR(0xb5, 0, 0x84)
	alarm := m.Next()
	if err := m.Run(alarm-1, nil); err != nil || m.Sleep() != 128 {
		t.Fatal(err, m)
	}
	if err := m.Step(); err != nil || m.Sleep() != 0 || m.Ticks() != 12+128*Hz/65536 || m.SFR(0xb5) != 4 {
		t.Fatal(err, m)
	}
}

func TestPageFDoesNotEnableOscillator(t *testing.T) {
	m := machine(t, Pins{}, 0x75, 0xa7, 15, 0x75, 0xb2, 128, 0x80, 0xfe)
	if err := m.Run(100, nil); err != nil || m.SFR(0xb2) != 0 || m.Next() != never {
		t.Fatal(err, m)
	}
}

func TestTimer3ADC(t *testing.T) {
	for _, div := range []int{1, 12} {
		var m *Machine
		var done []uint64
		m = machine(t, Pins{ADC: func(ch byte) uint16 {
			done = append(done, m.ADCCompletion())
			return 321
		}})
		if div == 1 {
			m.set(0x8e, 64)
		}
		m.set(0x91, 4)
		m.put(0x92, 65536-600)
		m.put(0x94, 65536-600)
		m.set(0xe8, 0x83)
		m.set(0x97, 17)
		for i := 1; i <= 3; i++ {
			end := uint64(i*600*div + 36)
			for m.Ticks() < end-4 {
				m.advanceTest(5)
			}
			if len(done) != i-1 || m.SFR(0xe8) != 0x93 || m.Next() != end {
				t.Fatal(i, done, m)
			}
			m.advanceTest(5)
			if len(done) != i || done[i-1] != end || m.SFR(0xe8) != 0xa3 || m.word(0xbd) != 321 {
				t.Fatal(i, done, m)
			}
			m.set(0xe8, 0x83)
		}
		for _, cn := range []byte{3, 0x80, 0x82} {
			m.set(0xe8, cn)
			m.advanceTest(600 * div)
			if m.Next() != never || len(done) != 3 {
				t.Fatal(cn, done, m)
			}
		}
	}
}

func (m *Machine) put(a byte, v uint16) { binary.LittleEndian.PutUint16(m.cpu.SFR[a-128:], v) }
