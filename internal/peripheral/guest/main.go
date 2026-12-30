//go:build wasm_unknown

// TinyGo peripheral reactor. The CPU links directly to its exports.
package main

import (
	"github.com/addrummond/djnz51/internal/peripheral/model"
	"github.com/addrummond/djnz51/internal/peripheral/registers"
)

var regs registers.File

//go:wasmimport host output
func output(source, value uint32)

var chip model.Machine
var sfr [128]byte

//go:wasmexport reset
func reset() {
	regs.Layout = layout
	regs.SMBInterrupt = !bb3
	regs.Reset(&sfr)
	chip.Reset(&sfr, model.Pins{}, func(v byte) { output(0, uint32(v)) }, bb3)
}

//go:wasmexport xpage
func xpage() uint32 { return uint32(regs.XPage(&sfr)) }

//go:wasmexport owns
func owns(a uint32) uint32 { return 1 }

//go:wasmexport poke
func poke(a, v uint32) { regs.Bank(&sfr, byte(a))[a-128] = byte(v) }

//go:wasmexport peek
func peek(a uint32) uint32 { return uint32(regs.Peek(&sfr, byte(a))) }

//go:wasmexport read
func read(a uint32) uint32 {
	v := peek(a)
	if regs.Bank(&sfr, byte(a)) == &sfr {
		return uint32(chip.ReadSFR(byte(a), byte(v)))
	}
	return v
}

//go:wasmexport write
func write(a, v uint32) uint32 {
	bank := regs.Bank(&sfr, byte(a))
	old := bank[a-128]
	bank[a-128] = byte(v)
	if bank == &sfr {
		chip.WriteSFR(byte(a), old, byte(v))
	}
	if regs.Inhibit(&sfr, byte(a), priorities) {
		return 1
	}
	return 0
}

//go:wasmexport pending
func pending(ie, ip uint32) uint32 {
	vector, priority, ok := regs.Pending(&sfr, byte(ie), byte(ip), priorities)
	if !ok {
		return 0
	}
	return 1<<16 | uint32(priority)<<8 | uint32(vector)
}

//go:wasmexport ack
func ack(v uint32) { regs.Ack(&sfr, byte(v)) }

//go:wasmexport reti
func reti() { regs.RETI(&sfr) }

//go:wasmexport channel
func channel(id, i uint32) uint32 {
	if id == 0 {
		if i == 32 {
			return 1
		}
		if i < 4 {
			return uint32("uart"[i])
		}
	}
	return 0
}

//go:wasmexport input
func input(id, v uint32) { chip.QueueInput(byte(v)) }

//go:wasmexport advance
func advance(now uint64) uint64 {
	chip.Advance(now)
	if chip.Sleep() != 0 {
		return chip.Next()
	}
	return 0
}

func main() {}
