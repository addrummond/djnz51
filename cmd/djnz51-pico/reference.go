//go:build tinygo && pico2 && c2reference

package main

import (
	"device/rp"
	"errors"
	"machine"
	"time"

	"github.com/addrummond/djnz51/internal/c2wire"
)

type reference struct{ c2wire.Bus }

func (r *reference) Reset() error {
	if err := r.Bus.Reset(); err != nil {
		return err
	}
	r.Interrupted = false
	return nil
}

func initEngine() *reference {
	initClock()
	return &reference{c2wire.Bus{Pins: pins{}}}
}

type pins struct{}

// SM0 owns only C2CK. Both potentially blocking instructions execute
// with the clock high. Preload the idle level before enabling the pad.
func initClock() {
	data.Configure(machine.PinConfig{Mode: machine.PinInput})
	ck.Configure(machine.PinConfig{Mode: machine.PinInputPullup})
	rp.RESETS.RESET.ClearBits(rp.RESETS_RESET_PIO0)
	for !rp.RESETS.RESET_DONE.HasBits(rp.RESETS_RESET_PIO0) {
	}
	p := rp.PIO0
	p.CTRL.Set(0)
	p.SetSM0_PINCTRL_SET_BASE(uint32(ck))
	p.SetSM0_PINCTRL_SET_COUNT(1)
	p.SM0_INSTR.Set(0xe001)    // set pins, 1
	p.SM0_INSTR.Set(0xe081)    // set pindirs, 1
	p.SM0_CLKDIV.Set(15 << 16) // 10 MHz at 150 MHz sysclk
	p.INSTR_MEM0.Set(0x80a0)   // pull block
	p.INSTR_MEM1.Set(0x6020)   // out x, 32
	p.INSTR_MEM2.Set(0xe000)   // set pins, 0
	p.INSTR_MEM3.Set(0x0043)   // jmp x--, 3
	p.INSTR_MEM4.Set(0xe301)   // set pins, 1 [3]
	p.INSTR_MEM5.Set(0x8020)   // push block
	p.SetSM0_EXECCTRL_WRAP_TOP(5)
	p.SM0_INSTR.Set(0) // jmp 0
	p.CTRL.Set(1)
	ck.Configure(machine.PinConfig{Mode: machine.PinPIO0})
}

func clock(count uint32) error {
	p := rp.PIO0
	p.TXF0.Set(count)
	for i := 0; p.GetFSTAT_RXEMPTY()&1 != 0; i++ {
		if i == 100000 {
			return errors.New("PIO clock timeout")
		}
	}
	_ = p.RXF0.Get()
	return nil
}
func (pins) Pulse() error { return clock(6) } // 800 ns low
func (p pins) Reset() error {
	p.Release()
	err := clock(400) // 40.2 us low
	time.Sleep(time.Millisecond)
	return err
}
func (pins) Drive(high bool) error {
	data.Set(high)
	rp.SIO.GPIO_OE_SET.Set(1 << data)
	return nil
}
func (pins) Release() error {
	rp.SIO.GPIO_OE_CLR.Set(1 << data)
	return nil
}
func (pins) Sample() (bool, error) { return data.Get(), nil }
