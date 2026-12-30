// Package c2pio encodes C2 frames for an RP2350 PIO state machine.
// Shift both registers right, side-set C2CK, use C2D for SET/OUT/IN/JMP.
// Both FIFO stalls occur with C2CK high and C2D released.
package c2pio

// A frame descriptor contains the transmit count minus one, LSB-first
// payload, WAIT loop budget, then the receive count minus one. Zero
// fields skip optional phases. No C2 instruction has a one-bit payload.
func Command(op, v byte) uint32 {
	n := 2
	bits := uint32(op)
	var wait, read uint32
	if op&2 == 0 {
		n += 2
		wait = 4095
	}
	if op&1 != 0 {
		bits |= uint32(v) << n
		n += 8
	} else {
		read = 7
	}
	return uint32(n-1) | bits<<4 | (wait|read<<12)<<(4+n)
}

// Pulse holds the clock low for cycles ticks without driving C2D.
func Pulse(cycles uint32) uint32 { return (cycles - 1) << 4 }

const (
	high = 1 << 12 // one mandatory side-set bit
	low  = 0
	nop  = 0xa042 // mov y,y
)

// At 10 MHz low time is 800 ns. Sample four ticks after the rising
// edge, allowing for the pin synchronizer. Each frame returns one word,
// with read data in bits 31:24 or all bits set on WAIT timeout.
var Program = [...]uint16{
	high | 0x80a0,        //  0 pull block
	high | 0x6024,        //  1 out x,4
	high | 0x003a,        //  2 jmp !x,26
	low | 7<<8 | nop,     //  3 START
	high | 4<<8 | nop,    //  4
	high | 1<<8 | 0x6001, // 5 out pins,1
	high | 3<<8 | 0xe081, // 6 set pindirs,1
	low | 7<<8 | nop,     // 7
	high | 4<<8 | 0x0045, // 8 jmp x--,5
	high | 3<<8 | 0xe080, // 9 set pindirs,0
	high | 0x604c,        // 10 out y,12
	high | 0x0072,        // 11 jmp !y,18
	low | 7<<8 | nop,     // 12 WAIT
	high | 3<<8 | nop,    // 13
	high | 0x00d2,        // 14 jmp pin,18
	high | 3<<8 | 0x008c, // 15 jmp y--,12
	high | 0xa0cb,        // 16 mov isr,!null
	high | 0x001d,        // 17 jmp 29
	high | 0x6024,        // 18 out x,4
	high | 3<<8 | 0x0039, // 19 jmp !x,25
	low | 7<<8 | nop,     // 20 RX
	high | 3<<8 | nop,    // 21
	high | 0x4001,        // 22 in pins,1
	high | 3<<8 | 0x0054, // 23 jmp x--,20
	high | nop,           // 24
	low | 7<<8 | 0x001d,  // 25 STOP, jmp 29
	high | 0x603c,        // 26 out x,28
	low | 0x005b,         // 27 jmp x--,27 (released strobe or reset)
	high | 3<<8 | nop,    // 28
	high | 0x8020,        // 29 push block
}
