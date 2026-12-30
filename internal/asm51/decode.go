package asm51

import (
	"fmt"
	"strings"
)

// Format renders one assembled instruction with its resolved branch address.
func Format(b []byte, pc int) string {
	op, _, dst := Decode(pc, b)
	if dst >= 0 {
		return fmt.Sprintf("%s 0x%04X", op, dst)
	}
	return op
}

// Decode returns the operation, byte length and optional branch destination.
func Decode(pc int, b []byte) (op string, size, target int) {
	target = -1
	if len(b) == 0 {
		return "", 0, -1
	}
	x := b[0]
	if len(b) >= 3 {
		switch x {
		case 0x85:
			return fmt.Sprintf("MOV 0x%02X, 0x%02X", b[2], b[1]), 3, -1
		case 0x90:
			return fmt.Sprintf("MOV DPTR, #0x%02X%02X", b[1], b[2]), 3, -1
		case 0x02, 0x12:
			op = "LJMP"
			if x == 0x12 {
				op = "LCALL"
			}
			return op, 3, int(b[1])<<8 | int(b[2])
		}
	}
	if len(b) >= 2 && x&15 == 1 {
		op = "AJMP"
		if x&16 != 0 {
			op = "ACALL"
		}
		return op, 2, (pc+2)&0xf800 | int(x&0xe0)<<3 | int(b[1])
	}
	op = strings.ReplaceAll(Form(x), "^", "%")
	if x == 0x85 || x == 0x90 {
		return "", 0, -1
	}
	size = 1
	for op != "" {
		k := strings.IndexAny(op, "%!~")
		if k < 0 {
			return
		}
		if size >= len(b) {
			break
		}
		v := b[size]
		size++
		if op[k] == '~' {
			return strings.TrimSpace(op[:k]), size, (pc + size + int(int8(v))) & 0xffff
		}
		prefix := ""
		if op[k] == '!' {
			prefix = "#"
		}
		op = op[:k] + fmt.Sprintf("%s0x%02X", prefix, v) + op[k+1:]
	}
	return "", 0, -1
}
