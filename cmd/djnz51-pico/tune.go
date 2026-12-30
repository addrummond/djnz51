//go:build tinygo && pico2 && !c2reference && c2stress

package main

import (
	"device/rp"
	"errors"

	"github.com/addrummond/djnz51/internal/c2pio"
)

// Only the bench build exposes timing controls. Change sample position
// without changing the total high time of a WAIT or receive bit.
func (*engine) Tune(div, delay byte) error {
	if div < 10 || div > 30 || delay < 3 || delay > 6 {
		return errors.New("unsupported PIO timing")
	}
	p := rp.PIO0
	p.CTRL.Set(0)
	p.SM0_CLKDIV.Set(uint32(div) << 16)
	before := uint32(delay-1) << 8
	after := uint32(7-delay) << 8
	p.INSTR_MEM13.Set(uint32(c2pio.Program[13]&0xf0ff) | before)
	p.INSTR_MEM15.Set(uint32(c2pio.Program[15]&0xf0ff) | after)
	p.INSTR_MEM21.Set(uint32(c2pio.Program[21]&0xf0ff) | before)
	p.INSTR_MEM23.Set(uint32(c2pio.Program[23]&0xf0ff) | after)
	p.CTRL.Set(1)
	return nil
}
