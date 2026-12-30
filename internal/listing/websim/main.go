//go:build wasm_unknown

// Command websim is the shared headless and offline debugger reactor.
// Only input, output and debugger operations cross the host boundary.
package main

import (
	"unsafe"

	"github.com/addrummond/djnz51/internal/debug51"
	"github.com/addrummond/djnz51/internal/target"
)

//go:wasmimport peripheral reset
func resetDevice()

//go:wasmimport peripheral owns
func owns(a uint32) uint32

//go:wasmimport peripheral read
func read(a uint32) uint32

//go:wasmimport peripheral write
func write(a, v uint32) uint32

//go:wasmimport peripheral peek
func peek(a uint32) uint32

//go:wasmimport peripheral poke
func poke(a, v uint32)

//go:wasmimport peripheral advance
func advance(now uint64) uint64

//go:wasmimport host output
func output(source, value uint32)

//go:wasmimport host counter
func counter(pc uint32, hits, cycles uint64)

//go:wasmimport host edge
func edge(pc, dst uint32, n uint64)

var m debug51.Machine
var name [64]byte
var failure [256]byte
var registers [128]byte

type bus struct{}

//go:wasmimport peripheral pending
func pending(ie, ip uint32) uint32

//go:wasmimport peripheral ack
func ack(vector uint32)

//go:wasmimport peripheral reti
func reti()

//go:wasmimport peripheral xpage
func xpage() uint32

func (bus) XPage() byte          { return byte(xpage()) }
func (bus) Reset()               { resetDevice() }
func (bus) Owns(a byte) bool     { return owns(uint32(a)) != 0 }
func (bus) Read(a byte) byte     { return byte(read(uint32(a))) }
func (bus) Peek(a byte) byte     { return byte(peek(uint32(a))) }
func (bus) Poke(a, v byte)       { poke(uint32(a), uint32(v)) }
func (bus) Write(a, v byte) bool { return write(uint32(a), uint32(v)) != 0 }
func (bus) Pending(ie, ip byte) (byte, byte, bool) {
	r := pending(uint32(ie), uint32(ip))
	return byte(r), byte(r >> 8), r != 0
}
func (bus) Ack(v byte)                { ack(uint32(v)) }
func (bus) RETI()                     { reti() }
func (bus) Advance(now uint64) uint64 { return advance(now) }

func reset(enabled bool) {
	if enabled {
		m.CPU.Device = bus{}
	}
	m.Reset()
}

func fail(err error) uint32 {
	clear(failure[:])
	copy(failure[:255], err.Error())
	return uint32(uintptr(unsafe.Pointer(&failure[0])))
}

//go:wasmexport load
func load(size, plugin, pc, length, capacity uint32) uint32 {
	dev, err := target.Parse(string(name[:size]))
	if err != nil {
		return fail(err)
	}
	m.CPU.Target = dev
	m.Output = func(s debug51.Source, v byte) { output(uint32(s), uint32(v)) }
	var h *target.Semihosting
	if pc != 0 {
		h = &target.Semihosting{Breakpoint: int(pc), Length: int(length), Buffer: int(length) + 1, Capacity: int(capacity), Space: "IDATA"}
	}
	if err = m.SetSemihosting(h); err != nil {
		return fail(err)
	}
	reset(plugin != 0)
	return 0
}

//go:wasmexport run
func run(n uint64, resume uint32) uint32 {
	hit, err := m.Run(n, resume != 0)
	if err != nil {
		return fail(err)
	}
	if hit {
		return 1
	}
	return 0
}

//go:wasmexport profile
func profile() {
	for pc, v := range m.Profile {
		counter(uint32(pc), v.Hits, v.Cycles)
		for dest, n := range v.Next {
			edge(uint32(pc), uint32(dest), n)
		}
	}
}

//go:wasmexport state
func state(i uint32) uint64 {
	switch i {
	case 0:
		return uint64(m.CPU.PC)
	case 1:
		return m.Instructions
	case 2:
		return m.CPU.Cycles
	case 3:
		return uint64(m.PeakSP)
	case 4:
		return m.Interrupts
	case 5:
		return m.InterruptCycles
	}
	return 0
}

//go:wasmexport buffer
func buffer(i uint32) uint32 {
	c := &m.CPU
	var p unsafe.Pointer
	switch i {
	case 0:
		p = unsafe.Pointer(&name)
	case 1:
		p = unsafe.Pointer(&c.Code)
	case 2:
		p = unsafe.Pointer(&m.Loaded)
	case 3:
		p = unsafe.Pointer(&m.Break)
	case 4:
		p = unsafe.Pointer(&c.IRAM)
	case 5:
		p = unsafe.Pointer(&c.XRAM)
	case 7:
		p = unsafe.Pointer(&m.PriorityCheck)
	case 6:
		for j := range registers {
			a := 128 + byte(j)
			registers[j] = c.Direct(a)
		}
		p = unsafe.Pointer(&registers)
	}
	return uint32(uintptr(p))
}

//go:wasmexport edit
func edit(a, v uint32) {
	c := &m.CPU
	c.SetDirect(byte(a), byte(v))
}

func main() {}
