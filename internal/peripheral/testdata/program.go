// Package testdata supplies raw 8051 firmware for the standalone mailbox chip.
package testdata

var Program = []struct {
	PC    int
	Bytes []byte
}{
	{0, []byte{0x85, 0x99, 0xb3}}, // emit bank zero
	{3, []byte{0x75, 0x9e, 0x42}},
	{6, []byte{0x85, 0x99, 0xb3}}, // emit mailbox
	{9, []byte{0x75, 0xa8, 0x80}}, // EA, then one instruction of inhibition
	{12, []byte{0x00}},
	{13, []byte{0x80, 0xfe}},
	{3 + 8*41, []byte{0x75, 0xb3, 'L'}},
	{6 + 8*41, []byte{0x32}},
	{3 + 8*42, []byte{0x75, 0xb3, 'H'}},
	{6 + 8*42, []byte{0x32}},
}
