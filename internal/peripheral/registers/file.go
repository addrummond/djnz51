// Package registers models the standard and EFM8 register files and
// interrupt controllers used by the bundled devices and CPU-only runs.
package registers

import (
	"math/bits"
	"slices"
)

// Layout contains the reset image and page aliases. Banks[0] marks
// page 0x0F registers. Banks[1:4] map pages 0x10, 0x20 and 0x30.
type Layout struct {
	Selector, Control byte
	XSelector, XMask  byte
	Timer2            bool
	Base, PageF       [128]byte
	Banks             [4][128]byte
}

type File struct {
	Layout
	SMBInterrupt bool
	pageF        [128]byte
	pages        [3][128]byte
	savedPages   [4]byte
}

func (c *File) Reset(base *[128]byte) {
	*base = c.Base
	c.pageF = c.PageF
	clear(c.pages[:])
	clear(c.savedPages[:])
	if c.Control != 0 {
		c.pages[0][c.Control-128] = 1
	}
}

// Unspecified pages and common SFRs use the page zero storage.
func (c *File) Bank(base *[128]byte, addr byte) *[128]byte {
	if c.Selector == 0 {
		return base
	}
	page := base[c.Selector-128]
	if page == 15 && c.Banks[0][addr-128] != 0 {
		return &c.pageF
	}
	if page >= 16 && page <= 48 && page&15 == 0 {
		if bank := c.Banks[page>>4][addr-128]; bank != 0 {
			return &c.pages[bank-1]
		}
	}
	return base
}

func (c *File) Peek(base *[128]byte, addr byte) byte {
	if addr == 0xd7 && c.Control != 0 && base[c.Selector-128] == 0x10 {
		i := c.pages[0][c.Control-128] >> 4 & 7
		if i == 0 {
			return base[c.Selector-128]
		}
		if i <= 4 {
			return c.savedPages[i-1]
		}
	}
	return c.Bank(base, addr)[addr-128]
}

func (c *File) Inhibit(base *[128]byte, addr byte, regs []int) bool {
	return (addr == 0xa8 || c.SMBInterrupt && (addr == 0xe6 || addr == 0xf6) || slices.Contains(regs, int(addr))) &&
		(addr != 0xf2 || c.Control == 0 || base[c.Selector-128] == 0x10)
}

func (c *File) autoPage() bool {
	return c.Control != 0 && c.pages[0][c.Control-128]&1 != 0
}

func (c *File) Pending(base *[128]byte, enabled, ip byte, regs []int) (byte, byte, bool) {
	t := base[0x88-128]
	var pending byte
	if t&0x02 != 0 {
		pending |= 1
	}
	if t&0x20 != 0 {
		pending |= 2
	}
	if t&0x08 != 0 {
		pending |= 4
	}
	if t&0x80 != 0 {
		pending |= 8
	}
	if base[0x98-128]&3 != 0 {
		pending |= 16
	}
	if c.Timer2 {
		t2 := base[0xc8-128]
		if t2&128 != 0 || t2&0x60 == 0x60 {
			pending |= 32
		}
	}
	pending &= enabled
	// Vector 7 follows the classic sources in polling order. SI stays
	// asserted until the handler clears it.
	if c.SMBInterrupt && base[0xe6-128]&1 != 0 && base[0xc0-128]&1 != 0 {
		pending |= 0x80
	}
	if pending == 0 {
		return 0, 0, false
	}
	// Filter on the most significant priority bit first. Ties retain
	// the hardware polling order (lowest vector first).
	level := 0
	for bit := len(regs) - 1; bit >= 0; bit-- {
		priority := ip
		if regs[bit] != 0xb8 {
			priority = base[regs[bit]-128]
		}
		if pending&0x80 != 0 {
			priority = priority&0x7f | (base[0xf6-128]&1)<<7
		}
		if bit == 1 && c.Control != 0 {
			priority = c.pages[0][regs[bit]-128]
		}
		if high := pending & priority; high != 0 {
			pending = high
			level |= 1 << bit
		}
	}

	return byte(bits.TrailingZeros8(pending)), byte(level), true
}

func (c *File) Ack(base *[128]byte, src byte) {
	t := base[0x88-128]
	// External flags clear on entry only for edge-triggered requests.
	// Serial flags are acknowledged by firmware.
	switch src {
	case 0:
		if t&1 != 0 {
			t &^= 0x02
		}
	case 1:
		t &^= 0x20
	case 2:
		if t&4 != 0 {
			t &^= 0x08
		}
	case 3:
		t &^= 0x80
	}
	base[0x88-128] = t
	// All simulated interrupt sources have flags on page zero.
	if c.autoPage() {
		copy(c.savedPages[1:], c.savedPages[:])
		c.savedPages[0] = base[c.Selector-128]
		base[c.Selector-128] = 0
	}
}

func (c *File) RETI(base *[128]byte) {
	if c.autoPage() {
		base[c.Selector-128] = c.savedPages[0]
		copy(c.savedPages[:], c.savedPages[1:])
	}
}

// XPage samples the external memory address latch independently of SFR paging.
func (c *File) XPage(base *[128]byte) byte {
	if c.XSelector == 0 {
		return 0
	}
	return base[c.XSelector-128] & c.XMask
}
