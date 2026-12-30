// Package debug51 runs bounded execution sessions and collects instruction
// profiles. It is shared by the native profiler and the offline debugger.
package debug51

import (
	"errors"

	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/target"
)

// Counter attributes machine cycles to the instruction that consumed them.
// Next counts actual successor addresses, including calls and returns.
type Counter struct {
	Hits, Cycles uint64
	Next         map[uint16]uint64
}

type Source byte

// All other source IDs belong to the peripheral module.
const Semihost Source = 1

type Machine struct {
	// PriorityCheck is shared with the WASM host. Each vector has a
	// declared level plus one (zero disables checking) and a result byte.
	// On the first mismatch, mark the declaration and latch the actual level.
	PriorityCheck [256 * 2]byte
	wake          uint64
	host          *target.Semihosting
	// Output is called synchronously in firmware order.
	Output func(Source, byte)

	CPU                                       emu.CPU
	Loaded, Break                             [65536]bool
	Profile                                   map[uint16]*Counter
	Instructions, Interrupts, InterruptCycles uint64
	PeakSP                                    byte
}

// Reset preserves the image and breakpoints.
func (m *Machine) Reset() {
	clear(m.CPU.IRAM[:])
	clear(m.CPU.XRAM[:])
	m.CPU.Reset()
	clear(m.PriorityCheck[:])
	m.wake = 0
	m.Profile = make(map[uint16]*Counter)
	m.Instructions, m.Interrupts, m.InterruptCycles = 0, 0, 0
	m.PeakSP = m.CPU.Direct(0x81)
}

func (m *Machine) SetSemihosting(h *target.Semihosting) error {
	if h != nil {
		pc := uint16(h.Breakpoint)
		if !h.Valid(m.CPU.Target, m.CPU.Code[pc], m.Loaded[pc]) {
			return errors.New("invalid semihosting breakpoint or mailbox")
		}
	}
	m.host = h
	return nil
}

var ErrUnmapped = errors.New("PC outside loaded image")

func (m *Machine) Step() error {
	c := &m.CPU
	if m.wake != 0 {
		if m.wake == ^uint64(0) || m.wake <= c.Cycles {
			return errors.New("invalid or missing peripheral wake event")
		}
		c.Cycles = m.wake
		c.Interrupt = false
		m.wake = c.Device.Advance(c.Cycles)
		return nil
	}
	pc, before := c.PC, c.Cycles
	if !m.Loaded[pc] {
		return ErrUnmapped
	}
	if err := c.Step(); err != nil {
		return err
	}
	if c.Device != nil {
		m.wake = c.Device.Advance(c.Cycles)
	}
	m.PeakSP = max(m.PeakSP, c.Direct(0x81))
	if c.Interrupt {
		index := int((c.PC-3)/8) * 2
		if want := m.PriorityCheck[index]; want != 0 && want&128 == 0 && want-1 != c.EntryPriority() {
			m.PriorityCheck[index] |= 128
			m.PriorityCheck[index+1] = c.EntryPriority()
		}
		m.Interrupts++
		m.InterruptCycles += c.Cycles - before
		return nil
	}
	// Only consume an executed trap. An interrupt can preempt the NOP
	// even when the PC already points to it.
	if h := m.host; h != nil && int(pc) == h.Breakpoint && m.Output != nil {
		n := int(c.IRAM[h.Length])
		if n > h.Capacity {
			return errors.New("invalid semihosting length")
		}
		for _, b := range c.IRAM[h.Buffer : h.Buffer+n] {
			m.Output(Semihost, b)
		}
	}
	m.Instructions++
	entry := m.Profile[pc]
	if entry == nil {
		entry = &Counter{Next: make(map[uint16]uint64)}
		m.Profile[pc] = entry
	}
	entry.Hits++
	entry.Cycles += c.Cycles - before
	entry.Next[c.PC]++
	return nil
}

// Run stops before the next breakpoint or after budget CPU steps. A resume
// can step past the current breakpoint once, including on a self-loop.
func (m *Machine) Run(budget uint64, resume bool) (hit bool, err error) {
	if !resume && m.Break[m.CPU.PC] {
		return true, nil
	}
	for range budget {
		if err := m.Step(); err != nil {
			return false, err
		}
		if m.Break[m.CPU.PC] {
			return true, nil
		}
	}
	return false, nil
}
