//go:build tinygo && pico2 && !c2reference

package main

import (
	"device/rp"
	"errors"
	"machine"
	"runtime/volatile"
	"time"
	"unsafe"

	"github.com/addrummond/djnz51/internal/c2pio"
)

type engine struct{}

func initEngine() *engine {
	data.Configure(machine.PinConfig{Mode: machine.PinInput})
	ck.Configure(machine.PinConfig{Mode: machine.PinInputPullup})
	rp.RESETS.RESET.ClearBits(rp.RESETS_RESET_PIO0)
	for !rp.RESETS.RESET_DONE.HasBits(rp.RESETS_RESET_PIO0) {
	}
	p := rp.PIO0
	p.CTRL.Set(0)
	// Preload the idle clock before handing either pin to PIO.
	p.SetSM0_PINCTRL_SET_BASE(uint32(ck))
	p.SetSM0_PINCTRL_SET_COUNT(1)
	p.SM0_INSTR.Set(0xe001)
	p.SM0_INSTR.Set(0xe081)
	p.SetSM0_PINCTRL_SET_BASE(uint32(data))
	p.SetSM0_PINCTRL_OUT_BASE(uint32(data))
	p.SetSM0_PINCTRL_OUT_COUNT(1)
	p.SetSM0_PINCTRL_IN_BASE(uint32(data))
	p.SetSM0_EXECCTRL_JMP_PIN(uint32(data))
	p.SetSM0_PINCTRL_SIDESET_BASE(uint32(ck))
	p.SetSM0_PINCTRL_SIDESET_COUNT(1)
	p.SM0_CLKDIV.Set(15 << 16)
	p.SM0_SHIFTCTRL.Set(3 << 18) // shift right, no auto push/pull
	mem := (*[32]volatile.Register32)(unsafe.Pointer(&p.INSTR_MEM0))
	for i, v := range c2pio.Program {
		mem[i].Set(uint32(v))
	}
	p.SetSM0_EXECCTRL_WRAP_TOP(uint32(len(c2pio.Program) - 1))
	p.SM0_INSTR.Set(0x1000) // jmp 0 side 1
	p.CTRL.Set(1)
	data.Configure(machine.PinConfig{Mode: machine.PinPIO0})
	ck.Configure(machine.PinConfig{Mode: machine.PinPIO0})
	return &engine{}
}

func runPIO(word uint32) (byte, error) {
	p := rp.PIO0
	p.TXF0.Set(word)
	for i := 0; p.GetFSTAT_RXEMPTY()&1 != 0; i++ {
		if i == 1000000 {
			return 0, errors.New("PIO stalled")
		}
	}
	result := p.RXF0.Get()
	if result == 0xffffffff {
		return 0, errors.New("C2 WAIT timeout")
	}
	return byte(result >> 24), nil
}

func (engine) Frame(op, v byte) (byte, error) { return runPIO(c2pio.Command(op, v)) }
func (engine) Pulse() error                   { _, err := runPIO(c2pio.Pulse(8)); return err }
func (engine) Reset() error {
	_, err := runPIO(c2pio.Pulse(400))
	time.Sleep(time.Millisecond)
	return err
}
