// A standalone example chip with two banks, a mailbox and nested interrupts.
// It uses no djnz51 packages or device definitions.
package main

//go:wasmimport host output
func output(id, v uint32)

var page, stage uint32
var bank [256]uint32

//go:wasmexport reset
func reset() {
	page, stage = 0, 0
	clear(bank[:])
	bank[0] = 'A'
	bank[0x42] = 'B'
}

//go:wasmexport xpage
func xpage() uint32 { return 0 }

//go:wasmexport owns
func owns(a uint32) uint32 {
	switch a {
	case 0x9e, 0x99, 0xb3:
		return 1
	}
	return 0
}

//go:wasmexport peek
func peek(a uint32) uint32 {
	if a == 0x9e {
		return page
	}
	return bank[page]
}

//go:wasmexport poke
func poke(a, v uint32) {
	if a == 0x9e {
		page = v
	} else {
		bank[page] = v
	}
}

//go:wasmexport read
func read(a uint32) uint32 {
	v := peek(a)
	if a == 0x99 {
		bank[page]++
	}
	return v
}

//go:wasmexport write
func write(a, v uint32) uint32 {
	if a == 0xb3 {
		output(0, v)
	} else {
		poke(a, v)
	}
	return 0
}

//go:wasmexport pending
func pending(ie, ip uint32) uint32 {
	switch stage {
	case 0:
		return 1<<16 | 2<<8 | 41
	case 1:
		return 1<<16 | 3<<8 | 42
	}
	return 0
}

//go:wasmexport ack
func ack(v uint32) {
	stage++
	output(2, v)
}

//go:wasmexport reti
func reti() { output(2, '!') }

//go:wasmexport advance
func advance(now uint64) uint64 { return 0 }

//go:wasmexport channel
func channel(id, i uint32) uint32 {
	if id == 0 && i < 5 {
		return uint32("trace"[i])
	}
	if id == 2 {
		if i == 32 {
			return 1
		}
		if i < 4 {
			return uint32("mail"[i])
		}
	}
	return 0
}

//go:wasmexport input
func input(id, v uint32) {
	if id == 2 && v != 10 {
		bank[0x42] = v
	}
}

func main() {}
