package listing

import (
	"fmt"
	"strings"

	"github.com/addrummond/djnz51/internal/ihex"
)

// Match the final machine instructions, including outlined code. A sequence
// must be contiguous and have no alternate entry after its first instruction.
// Data bytes can have the same encodings and never get instruction notes.
func explainIdioms(rows []instruction, image ihex.Image) {
	entries := map[int]bool{}
	for _, r := range rows {
		if r.Target >= 0 {
			entries[r.Target] = true
		}
	}
	for i := range rows {
		r := &rows[i]
		if strings.HasPrefix(r.Op, "DB ") {
			continue
		}
		pc := uint32(r.PC)
		op, x := image[pc], image[pc+1]
		adjacent := func(j int) bool {
			if j < 0 || j+1 >= len(rows) {
				return false
			}
			p, q := rows[j], rows[j+1]
			return !entries[q.PC] && p.Owner == q.Owner && p.PC+(len(p.Bytes)+1)/3 == q.PC && !strings.HasPrefix(p.Op, "DB ") && !strings.HasPrefix(q.Op, "DB ")
		}
		var next, prev byte
		if adjacent(i) {
			next = image[uint32(rows[i+1].PC)]
		}
		if adjacent(i - 1) {
			prev = image[uint32(rows[i-1].PC)]
		}
		switch {
		case op == 0x95 && x == 0xe0:
			switch {
			case prev == 0x33:
				r.Idiom = "Sign extension: RLC put the sign in C, so A − A − C gives 0x00 or 0xFF"
			case next == 0x54:
				r.Idiom = fmt.Sprintf("A − A − C makes a mask. The AND selects 0x%02X if C was set, otherwise 0", image[pc+3])
			default:
				r.Idiom = "A − A − C gives 0xFF for set carry, 0 otherwise"
			}
		case op == 0x24 && x != 0 && (next == 0x40 || next == 0x50):
			// The same sequence can check addition overflow or compare A
			// with a constant. Show the encoded addend in either case.
			r.Idiom = fmt.Sprintf("Adding %d sets carry if unsigned A was at least %d", x, 256-int(x))
		case (op == 0xb4 || op >= 0xb8 && op <= 0xbf) && r.Target == r.PC+3:
			r.Idiom = fmt.Sprintf("Both paths reach the next instruction. C is set if the unsigned operand is below %d", x)
		case op == 0x25 && x == 0xe0:
			r.Idiom = "Double A. The old top bit moves into carry"
		case op == 0x33 && prev == 0xe4:
			r.Idiom = "Rotate carry into the cleared byte to get 0 or 1"
		case op == 0x33 && prev == 0xa2 && adjacent(i-2) && image[uint32(rows[i-2].PC)] == 0xe4:
			r.Idiom = "Rotate the selected bit into the cleared byte to get 0 or 1"
		case op == 0x13 && prev == 0xa2 && image[pc-1] == 0xe7:
			r.Idiom = "Shift right with the sign bit copied back into bit 7"
		case op == 0x64 && x == 0x80 && (next == 0x24 || next == 0x95 || next == 0x94):
			r.Idiom = "Flip bit 7 to put signed bytes in unsigned order"
		case op == 0x14 && (next == 0x60 || next == 0x70):
			r.Idiom = "The zero test now compares the original A with 1"
		case op == 0xd2 && (x == 0xd3 || x == 0xd4):
			r.Idiom = fmt.Sprintf("Set RS%d for this handler. POP PSW restores the suspended bank", x-0xd3)
		case op == 0xc2 && (x == 0xd3 || x == 0xd4):
			r.Idiom = fmt.Sprintf("Clear RS%d in case a lower priority selected a different bank", x-0xd3)
		case op == 0x10 && x == 0xaf && image[pc+2] == 1 && prev == 0x74 && image[pc-1] == 1 && next == 0xe4:
			r.Idiom = "Mask interrupts and skip CLR A if EA was set. A records the entry state"
		case op == 0x92 && x == 0xaf && prev == 0xa2 && image[pc-1] == 0xe0:
			r.Idiom = "Restore EA from bit 0 of A without changing individual interrupt enables"
		case op == 0xc6 && prev == 0x74 && image[pc-1] == 1:
			r.Idiom = "Store 1 and return the old byte in A in a single instruction"
		case op == 0x10:
			r.Idiom = "Test and clear in one instruction. Branch only if the bit was set"
		case op == 0xb2:
			r.Idiom = "Toggle this bit in place without using carry"
		case op == 0xce && (next == 0x33 || next == 0x13):
			r.Idiom = "Swap bytes while keeping the shifted bit in carry"
		case op == 0x73:
			r.Idiom = "A is a byte offset into the jump table at DPTR"
		case op == 0xd5 && image[pc+2] == 2 && next == 0x80 && image[pc+4] == 3 && adjacent(i+1) && image[pc+5] == 2:
			r.Idiom = "A nonzero count takes the long jump. Zero skips it"
		case op == 0x34 && x == 0:
			r.Idiom = "Add only the incoming carry"
		case op == 0x94 && x == 0:
			r.Idiom = "Subtract only the incoming borrow"
		}
	}
}
