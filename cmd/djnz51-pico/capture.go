//go:build tinygo && pico2

package main

import (
	"device/rp"
	"errors"
	"runtime/volatile"
	"unsafe"

	"github.com/addrummond/djnz51/internal/c2wire"
)

// PIO1 only observes GP3. PIO0 keeps C2CK high and C2D released.
// Count two-clock iterations between edges, starting with a low pulse.
var pulseProgram = [...]uint16{
	0x20a0, // 0 wait 1 pin 0
	0x2020, // 1 wait 0 pin 0
	0xa02b, // 2 mov x, !null
	0x00c6, // 3 jmp pin, 6
	0x0043, // 4 jmp x--, 3
	0x0003, // 5 jmp 3
	0xa0c9, // 6 mov isr, !x
	0x8020, // 7 push block
	0xa02b, // 8 mov x, !null
	0x00cd, // 9 jmp pin, 13
	0xa0c9, // 10 mov isr, !x
	0x8020, // 11 push block
	0x0002, // 12 jmp 2
	0x0049, // 13 jmp x--, 9
	0x0009, // 14 jmp 9
}

// PIO has only eight FIFO entries. DMA channel 2 keeps collecting
// edges while USB CDC is busy. The hardware wraps the low address bits,
// so select a naturally aligned ring within static storage.
const (
	ringBits       = 12
	ringBytes      = 1 << ringBits
	ringWords      = ringBytes / 4
	transferPeriod = 1 << 27
	chainSelf      = 2 << rp.DMA_CH2_CTRL_TRIG_CHAIN_TO_Pos
)

var edgeStorage [2 * ringWords]volatile.Register32

type capture struct {
	ring     []volatile.Register32
	consumed uint32
	pad      uint32
	decoder  c2wire.C2DDecoder
	seq      uint32
	ticks    uint64
}

func (c *capture) Start() {
	*c = capture{pad: rp.PADS_BANK0.GPIO3.Get(), seq: 1}
	c.decoder.Edge(0, false, 1)
	rp.PADS_BANK0.GPIO3.Set(c.pad&^rp.PADS_BANK0_GPIO3_PDE | rp.PADS_BANK0_GPIO3_PUE)
	rp.RESETS.RESET.SetBits(rp.RESETS_RESET_PIO1)
	rp.RESETS.RESET.ClearBits(rp.RESETS_RESET_PIO1)
	for !rp.RESETS.RESET_DONE.HasBits(rp.RESETS_RESET_PIO1) {
	}
	p := rp.PIO1
	p.SM0_CLKDIV.Set(15 << 16)
	p.SetSM0_PINCTRL_IN_BASE(uint32(data))
	p.SetSM0_EXECCTRL_JMP_PIN(uint32(data))
	p.SM0_SHIFTCTRL.Set(rp.PIO0_SM0_SHIFTCTRL_FJOIN_RX)
	mem := (*[32]volatile.Register32)(unsafe.Pointer(&p.INSTR_MEM0))
	for i, v := range pulseProgram {
		mem[i].Set(uint32(v))
	}
	p.SM0_INSTR.Set(0)
	base := uintptr(unsafe.Pointer(&edgeStorage[0]))
	offset := (-base & (ringBytes - 1)) / 4
	c.ring = edgeStorage[offset : offset+ringWords]
	rp.RESETS.RESET.ClearBits(rp.RESETS_RESET_DMA)
	for !rp.RESETS.RESET_DONE.HasBits(rp.RESETS_RESET_DMA) {
	}
	dma := rp.DMA
	dma.CH2_READ_ADDR.Set(uint32(uintptr(unsafe.Pointer(&p.RXF0))))
	dma.CH2_WRITE_ADDR.Set(uint32(uintptr(unsafe.Pointer(&c.ring[0]))))
	dma.CH2_TRANS_COUNT.Set(rp.DMA_CH2_TRANS_COUNT_MODE_TRIGGER_SELF<<rp.DMA_CH2_TRANS_COUNT_MODE_Pos | transferPeriod)
	dma.CH2_CTRL_TRIG.Set(rp.DMA_CH2_CTRL_TRIG_TREQ_SEL_PIO1_RX0<<rp.DMA_CH2_CTRL_TRIG_TREQ_SEL_Pos |
		chainSelf | rp.DMA_CH2_CTRL_TRIG_RING_SEL | ringBits<<rp.DMA_CH2_CTRL_TRIG_RING_SIZE_Pos |
		rp.DMA_CH2_CTRL_TRIG_INCR_WRITE | rp.DMA_CH2_CTRL_TRIG_DATA_SIZE_SIZE_WORD<<rp.DMA_CH2_CTRL_TRIG_DATA_SIZE_Pos | rp.DMA_CH2_CTRL_TRIG_EN)
	p.CTRL.Set(1)
}

func (c *capture) Stop() {
	rp.PIO1.CTRL.Set(0)
	// Disable chaining before aborting (RP2350-E5).
	dma := rp.DMA
	dma.CH2_AL1_CTRL.Set(chainSelf)
	dma.CHAN_ABORT.Set(1 << 2)
	for dma.CHAN_ABORT.HasBits(1<<2) || dma.CH2_CTRL_TRIG.HasBits(rp.DMA_CH2_CTRL_TRIG_BUSY) {
	}
	dma.INTR.Set(1 << 2)
	rp.PADS_BANK0.GPIO3.Set(c.pad)
}

func (c *capture) Read() (byte, bool, error) {
	p := rp.PIO1
	if rp.DMA.CH2_CTRL_TRIG.HasBits(rp.DMA_CH2_CTRL_TRIG_AHB_ERROR) {
		return 0, false, errors.New("C2D DMA error")
	}
	for range 20 {
		if p.FDEBUG.HasBits(1 << rp.PIO0_FDEBUG_RXSTALL_Pos) {
			return 0, false, errors.New("C2D edge FIFO stalled")
		}
		// The transfer counter reloads after a whole number of ring laps.
		remaining := rp.DMA.CH2_TRANS_COUNT.Get() & rp.DMA_CH2_TRANS_COUNT_COUNT_Msk
		available := (transferPeriod - remaining - c.consumed) & (transferPeriod - 1)
		if available >= ringWords {
			return 0, false, errors.New("C2D edge buffer overflow")
		}
		if available == 0 {
			break
		}
		c.ticks += uint64(c.ring[c.consumed%ringWords].Get()) + 2
		c.consumed++
		c.seq++
		if b, ok := c.decoder.Edge(c.ticks, c.seq%2 == 0, c.seq); ok {
			return b, true, nil
		}
	}
	return 0, false, nil
}
