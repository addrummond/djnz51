package listing

import (
	"fmt"
	"github.com/addrummond/djnz51/internal/asm51"
)

func decode(pc int, b []byte, data bool) (op string, size, target int) {
	if data {
		return fmt.Sprintf("DB 0x%02X", b[0]), 1, -1
	}
	return asm51.Decode(pc, b)
}
