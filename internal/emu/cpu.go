// Package emu executes classic MCS-51 instructions. The CPU has separate
// code, internal and external memory, including 256 bytes of internal RAM
// so upper indirect locations are distinct from direct SFR accesses.
package emu

import (
	"fmt"
	"math/bits"

	"github.com/addrummond/djnz51/internal/peripheral/layout"
	"github.com/addrummond/djnz51/internal/peripheral/registers"
	"github.com/addrummond/djnz51/internal/target"
)

// SFRBus observes CPU accesses to page-zero and common registers.
// Debugger accesses and peripheral updates bypass the hooks.
type SFRBus interface {
	ReadSFR(addr, value byte) byte
	WriteSFR(addr, old, value byte)
}

// Device owns its register banking, reset values and interrupt controller.
// Owns is sampled at reset. Peek and Poke are side-effect-free debugger
// accesses. Write returns true to defer polling for one instruction.
// Pending reports vector, priority and whether a request exists.
// Advance returns zero while awake or an absolute wake deadline.
type Device interface {
	Reset()
	Owns(addr byte) bool
	XPage() byte // upper address byte for MOVX @Ri
	Peek(addr byte) byte
	Poke(addr, value byte)
	Read(addr byte) byte
	Write(addr, value byte) bool
	Pending(ie, ip byte) (vector, priority byte, ok bool)
	Ack(vector byte)
	RETI()
	Advance(now uint64) uint64
}

type CPU struct {
	Bus        SFRBus
	Device     Device
	claimed    [128]bool
	Registers  registers.File
	Target     target.Profile
	taken      bool
	PC         uint16
	IRAM       [256]byte
	SFR        [128]byte // indexed by direct address minus 0x80
	Code, XRAM [65536]byte
	Cycles     uint64                 // target timing units
	Interrupt  bool                   // last Step entered an interrupt handler
	OnWrite    func(addr, value byte) // observes internal RAM writes, including unchanged values

	// Only strictly increasing priorities may nest.
	active    [256]byte
	depth     int
	inhibit   bool
	executing bool
}

const (
	sp   = 0x81
	dpl  = 0x82
	dph  = 0x83
	tcon = 0x88
	scon = 0x98
	p2   = 0xa0
	ie   = 0xa8
	ip   = 0xb8
	psw  = 0xd0
	acc  = 0xe0
	breg = 0xf0

	carry    = 0x80
	aux      = 0x40
	overflow = 0x04
)

// Reset preserves the program, internal and external RAM, and watchpoint.
func (c *CPU) Reset() {
	c.PC, c.Cycles, c.depth = 0, 0, 0
	c.Interrupt, c.inhibit, c.executing = false, false, false
	clear(c.SFR[:])
	clear(c.claimed[:])
	if c.Device == nil {
		c.Registers.Layout = layout.For(c.Target)
		c.Registers.Reset(&c.SFR)
		return
	}
	c.SFR[sp-128] = 7
	c.Device.Reset()
	for i := range c.claimed {
		a := byte(i + 128)
		switch a {
		case sp, dpl, dph, ie, ip, acc, psw, breg:
			continue
		}
		c.claimed[i] = c.Device.Owns(a)
	}
}

func (c *CPU) Direct(addr byte) byte {
	if addr < 128 {
		return c.IRAM[addr]
	}
	if c.claimed[addr-128] {
		if c.executing {
			return c.Device.Read(addr)
		}
		return c.Device.Peek(addr)
	}
	if c.Device != nil {
		return c.SFR[addr-128]
	}
	v := c.Registers.Peek(&c.SFR, addr)
	if c.Bus != nil && c.executing && c.Registers.Bank(&c.SFR, addr) == &c.SFR {
		return c.Bus.ReadSFR(addr, v)
	}
	return v
}

func (c *CPU) write(addr, value byte) {
	c.IRAM[addr] = value
	if c.OnWrite != nil {
		c.OnWrite(addr, value)
	}
}

func (c *CPU) SetDirect(addr, value byte) {
	if addr < 0x80 {
		c.write(addr, value)
		return
	}
	if c.Device != nil {
		if c.claimed[addr-128] {
			if c.executing {
				if c.Device.Write(addr, value) {
					c.inhibit = true
				}
			} else {
				c.Device.Poke(addr, value)
			}
		} else {
			c.SFR[addr-128] = value
			if c.executing && (addr == ie || addr == ip) {
				c.inhibit = true
			}
		}
		return
	}
	if c.executing && c.Registers.Inhibit(&c.SFR, addr, c.Target.PrioritySFRs()) {
		c.inhibit = true
	}
	bank := c.Registers.Bank(&c.SFR, addr)
	old := bank[addr-128]
	bank[addr-128] = value
	if c.Bus != nil && c.executing && bank == &c.SFR {
		c.Bus.WriteSFR(addr, old, value)
	}
}

func (c *CPU) bank(n byte) byte { return c.Direct(psw)&0x18 | n&7 }
func (c *CPU) Reg(n byte) byte  { return c.IRAM[c.bank(n)] }

func (c *CPU) dptr() uint16 { return uint16(c.Direct(dph))<<8 | uint16(c.Direct(dpl)) }

func (c *CPU) setDPTR(n uint16) {
	c.SetDirect(dph, byte(n>>8))
	c.SetDirect(dpl, byte(n))
}

func (c *CPU) flag(mask byte, set bool) {
	p := c.Direct(psw) &^ mask
	if set {
		p |= mask
	}
	c.SetDirect(psw, p)
}

func bitAddress(bit byte) byte {
	if bit < 0x80 {
		return 0x20 + bit/8
	}
	return bit &^ 7
}

func (c *CPU) bit(bit byte) bool { return c.Direct(bitAddress(bit))&(1<<(bit&7)) != 0 }

func (c *CPU) setBit(bit byte, set bool) {
	addr := bitAddress(bit)
	mask := byte(1 << (bit & 7))
	v := c.Direct(addr) &^ mask
	if set {
		v |= mask
	}
	c.SetDirect(addr, v)
}

func (c *CPU) fetch() byte {
	b := c.Code[c.PC]
	c.PC++
	return b
}

func (c *CPU) word() uint16 {
	hi := c.fetch()
	return uint16(hi)<<8 | uint16(c.fetch())
}

func (c *CPU) branch(taken bool) {
	c.taken = taken
	delta := int8(c.fetch())
	if taken {
		c.PC += uint16(delta)
	}
}

func (c *CPU) push(v byte) {
	s := c.Direct(sp) + 1
	c.SetDirect(sp, s)
	c.write(s, v)
}

func (c *CPU) pop() byte {
	s := c.Direct(sp)
	c.SetDirect(sp, s-1)
	return c.IRAM[s]
}

func (c *CPU) call(target uint16) {
	c.push(byte(c.PC))
	c.push(byte(c.PC >> 8))
	c.PC = target
}

// EntryPriority returns the priority accepted by the last interrupt step.
func (c *CPU) EntryPriority() byte {
	if !c.Interrupt {
		return 0
	}
	return c.active[c.depth-1]
}

func (c *CPU) interrupt() bool {
	enabled := c.SFR[ie-128]
	if enabled&128 == 0 || c.depth == len(c.active) {
		return false
	}
	var src, level byte
	var ok bool
	if c.Device != nil {
		src, level, ok = c.Device.Pending(enabled, c.SFR[ip-128])
	} else {
		src, level, ok = c.Registers.Pending(&c.SFR, enabled, c.SFR[ip-128], c.Target.PrioritySFRs())
	}
	if !ok || c.depth > 0 && level <= c.active[c.depth-1] {
		return false
	}
	if c.Device != nil {
		c.Device.Ack(src)
	} else {
		c.Registers.Ack(&c.SFR, src)
	}
	c.active[c.depth] = level
	c.depth++
	c.call(3 + 8*uint16(src))
	if c.Target.CIP51() {
		c.Cycles += 5
	} else {
		c.Cycles += 2
	}
	return true
}

// Step executes one instruction or the hardware call to an interrupt vector.
// A reserved opcode stops before execution and leaves the PC at the fault.
func (c *CPU) Step() error {
	c.Interrupt = !c.inhibit && c.interrupt()
	if c.Interrupt {
		return nil
	}
	op := c.Code[c.PC]
	switch op {
	case 0xe0, 0xe2, 0xe3, 0xf0, 0xf2, 0xf3:
		if c.Target.Name != "" && int(c.external(op)) >= c.Target.XDATABytes {
			return fmt.Errorf("MOVX outside XDATA on %s at 0x%04X", c.Target.Name, c.PC)
		}
	}
	if op == 0xa5 && !c.Target.CIP51() {
		return fmt.Errorf("reserved opcode 0xA5 at 0x%04X", c.PC)
	}
	// A write to IE or IP and RETI defer polling for one instruction.
	c.inhibit = false
	c.executing = true
	c.PC++
	c.taken = false
	if op != 0xa5 {
		c.execute(op)
	}
	base, extra := c.Target.Timing(op)
	if c.taken {
		base += extra
	}
	c.Cycles += uint64(base)
	c.executing = false
	c.flag(1, bits.OnesCount8(c.Direct(acc))&1 != 0)
	return nil
}
