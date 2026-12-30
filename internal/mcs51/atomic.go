package mcs51

import (
	"github.com/addrummond/djnz51/internal/asm51"
	"github.com/addrummond/djnz51/internal/ir"
)

// Keep the complete EA transition opaque to register forwarding. JBC
// captures and clears EA indivisibly. Restore only EA, never the whole IE.
func atomicBlock(i ir.Inst) *asm51.Block {
	b := *i.Assembly
	switch i.Atomic.Phase {
	case "enter":
		// MOV A,#1 / JBC EA,done / CLR A / done:
		b.Rows = []asm51.Row{{Bytes: []byte{0x74, 1}}, {Bytes: []byte{0x10, 0xaf, 1}}, {Bytes: []byte{0xe4}}}
		b.Registers = []int{acc}
	case "leave":
		// MOV C,ACC.0 / MOV EA,C
		b.Rows = []asm51.Row{{Bytes: []byte{0xa2, 0xe0}}, {Bytes: []byte{0x92, 0xaf}}}
	case "flag":
		// Atomic flags live in internal RAM. XCH A,@R0 both sets the
		// flag and returns the previous byte in a single instruction.
		b.Rows = []asm51.Row{{Bytes: []byte{0x74, 1}}, {Bytes: []byte{0xc6}}}
		b.Registers = []int{acc, 0}
	}
	return &b
}
