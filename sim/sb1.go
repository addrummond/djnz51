// Package sim runs 8051 images with the same peripheral models as the WASM plugins.
package sim

import (
	"encoding/binary"
	"fmt"

	"github.com/addrummond/djnz51/internal/asm51"
	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/peripheral/model"
	"github.com/addrummond/djnz51/internal/target"
)

const Hz = 24500000
const never = ^uint64(0)

// Pins callbacks run on the simulation thread. ADC returns a ten-bit
// result and Sense returns one raw conversion in CS0DH:CS0DL units.
type Pins struct {
	UART    func(byte)
	ADC     func(channel byte) uint16
	Sense   func(channel byte) uint16
	Port    func(addr, value byte)
	Address func(address byte) bool
	Send    func(value byte) bool
	Stop    func()
}

type Machine struct {
	chip         model.Machine
	cpu          emu.CPU
	loaded       [65536]bool
	pins         Pins
	wake         uint64
	Interrupts   [256]uint64
	Instructions uint64
	Events       uint64 // batches of completed scheduled peripheral events
}

func NewSB1(hex []byte, p Pins) (*Machine, error) {
	return New("efm8sb10f8g", hex, p)
}

// New links the selected model directly into an embedded Go application.
func New(name string, hex []byte, p Pins) (*Machine, error) {
	return newMachine(name, hex, p, nil)
}

// Device supplies register, interrupt and clock behavior for a custom machine.
// Input and output can be exposed directly by the implementation.
type Device = emu.Device

// NewWithDevice uses name for the CPU profile and d for the peripherals.
func NewWithDevice(name string, hex []byte, d Device) (*Machine, error) {
	if d == nil {
		return nil, fmt.Errorf("missing simulator device")
	}
	return newMachine(name, hex, Pins{}, d)
}

func newMachine(name string, hex []byte, p Pins, d Device) (*Machine, error) {
	image, err := ihex.Parse(hex)
	if err != nil {
		return nil, err
	}
	m := &Machine{pins: p}
	m.cpu.Target, err = target.Parse(name)
	if err != nil {
		return nil, err
	}
	for i := range m.cpu.Code {
		m.cpu.Code[i] = 255
	}
	for addr, b := range image {
		if addr >= uint32(m.cpu.Target.FlashBytes) {
			return nil, fmt.Errorf("code outside flash at %x", addr)
		}
		m.cpu.Code[addr] = b
		m.loaded[addr] = true
	}
	m.cpu.Device = d
	if d == nil && !m.cpu.Target.EFM8SB1() && m.cpu.Target.Name != "efm8bb31f64g" {
		return nil, fmt.Errorf("no peripheral model for %s", name)
	}
	m.Reset()
	return m, nil
}

// QueueInput feeds the bundled UART. Custom devices expose their own queues.
func (m *Machine) QueueInput(data []byte) {
	if m.cpu.Device != nil {
		return
	}
	for _, b := range data {
		m.chip.QueueInput(b)
	}
}
func (m *Machine) Reset() {
	m.cpu.Reset()
	clear(m.cpu.IRAM[:])
	clear(m.cpu.XRAM[:])
	clear(m.Interrupts[:])
	m.Events, m.Instructions = 0, 0
	m.wake = 0
	if m.cpu.Device != nil {
		return
	}
	p := m.pins
	m.chip.Reset(&m.cpu.SFR, model.Pins{
		ADC: p.ADC, Port: p.Port, Address: p.Address, Send: p.Send, Stop: p.Stop,
		Sense: p.Sense,
	}, p.UART, !m.cpu.Target.EFM8SB1())
	m.cpu.Bus = &m.chip
	m.cpu.Registers.Timer2 = true
	m.cpu.Registers.SMBInterrupt = m.cpu.Target.EFM8SB1()
}
func (m *Machine) Ticks() uint64   { return m.cpu.Cycles }
func (m *Machine) PC() uint16      { return m.cpu.PC }
func (m *Machine) RAM(a byte) byte { return m.cpu.IRAM[a] }
func (m *Machine) SFR(a byte) byte {
	if m.cpu.Device != nil {
		return m.cpu.Direct(a)
	}
	return m.cpu.SFR[a-128]
}
func (m *Machine) set(a, v byte)      { m.cpu.SFR[a-128] = v }
func (m *Machine) word(a byte) uint16 { return binary.LittleEndian.Uint16(m.cpu.SFR[a-128:]) }

func (m *Machine) Sleep() byte {
	if m.wake != 0 {
		return 1
	}
	return m.chip.Sleep()
}
func (m *Machine) Next() uint64 {
	if m.cpu.Device != nil {
		if m.wake != 0 {
			return m.wake
		}
		return never
	}
	return m.chip.Next()
}
func (m *Machine) Disassemble(pc uint16) (string, int) {
	b := m.cpu.Code[pc:]
	_, n, _ := asm51.Decode(int(pc), b)
	if n == 0 {
		return "?", 1
	}
	return asm51.Format(b, int(pc)), n
}
func (m *Machine) String() string {
	op, _ := m.Disassemble(m.PC())
	if m.cpu.Device != nil {
		return fmt.Sprintf("PC %04X at %d ticks", m.PC(), m.Ticks())
	}
	return fmt.Sprintf("PC %04X %s at %d ticks, next %d, IE %02X EIE1 %02X SMB %02X ADC %02X CS %02X T3 %04X PMU %02X", m.PC(), op, m.Ticks(), m.Next(), m.SFR(0xa8), m.SFR(0xe6), m.SFR(0xc0), m.SFR(0xe8), m.SFR(0xb0), m.word(0x94), m.SFR(0xb5))
}

// ADCCompletion returns the conversion tick during the ADC callback.
func (m *Machine) ADCCompletion() uint64 { return m.chip.ADCCompletion() }

func (m *Machine) WriteSFR(a, old, v byte) {
	if d := m.cpu.Device; d != nil {
		if d.Owns(a) {
			d.Write(a, v)
		} else {
			m.cpu.SetDirect(a, v)
		}
		return
	}
	m.set(a, v)
	m.chip.WriteSFR(a, old, v)
}

func (m *Machine) ReadSFR(a, v byte) byte {
	if d := m.cpu.Device; d != nil {
		if d.Owns(a) {
			return d.Read(a)
		}
		return v
	}
	return m.chip.ReadSFR(a, v)
}

// Step executes one instruction, interrupt entry or sleeping event.
func (m *Machine) Step() error {
	if m.Sleep() != 0 {
		if m.Next() == never || m.Next() <= m.Ticks() {
			return fmt.Errorf("no wake event: %s", m)
		}
		m.cpu.Cycles = m.Next()
		m.advance()
		return nil
	}
	if !m.loaded[m.cpu.PC] {
		return fmt.Errorf("unmapped PC: %s", m)
	}

	if err := m.cpu.Step(); err != nil {
		return err
	}
	if m.cpu.Interrupt {
		m.Interrupts[(m.cpu.PC-3)/8]++
	} else {
		m.Instructions++
	}
	m.advance()
	return nil
}

// Run stops at the tick deadline or predicate, evaluated between instructions.
func (m *Machine) Run(until uint64, stop func() bool) error {
	for m.Ticks() < until {
		if stop != nil && stop() {
			return nil
		}
		if m.Sleep() != 0 && m.Next() > until {
			m.cpu.Cycles = until
			m.advance()
			return nil
		}
		if err := m.Step(); err != nil {
			return err
		}
	}
	return nil
}

func (m *Machine) advance() {
	if m.cpu.Device != nil {
		m.wake = m.cpu.Device.Advance(m.Ticks())
		return
	}
	m.chip.Advance(m.cpu.Cycles)
	m.Events = m.chip.Events
}
