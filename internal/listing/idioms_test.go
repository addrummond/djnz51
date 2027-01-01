package listing

import (
	"fmt"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ihex"
)

func TestListingIdioms(t *testing.T) {
	for _, tc := range []struct {
		code []byte
		at   int
		hint string
	}{
		{[]byte{0xe4, 0x93, 0x80, 0}, 1, ""},
		{[]byte{0xe4, 0x93, 0x80, 0}, 2, ""},
		{[]byte{0x60, 1, 0xe4, 0x93}, 2, ""},
		{[]byte{0x95, 0xe0, 0x54, 28}, 0, "0x1C"},
		{[]byte{0x33, 0x95, 0xe0}, 1, "Sign extension"},
		{[]byte{0x24, 0x02, 0x40, 0x0c, 0x9a, 0x50, 9}, 0, "Adding 2 sets carry if unsigned A was at least 254"},
		{[]byte{0x24, 0xf8, 0x50, 1}, 0, "Adding 248 sets carry if unsigned A was at least 8"},
		{[]byte{0xb4, 3, 0}, 0, "below 3"},
		{[]byte{0xbd, 42, 3}, 0, ""},
		{[]byte{0xe4, 0xa2, 42, 0x33}, 2, "0 or 1"},
		{[]byte{0xa2, 0xe7, 0x13}, 1, "sign bit"},
		{[]byte{0x10, 7, 3}, 0, "Test and clear"},
		{[]byte{0x60, 2, 0x24, 0xf8, 0x40, 1}, 1, ""},
	} {
		var rows []instruction
		image := ihex.Image{}
		for j, v := range tc.code {
			image[uint32(j)] = v
		}
		for pc := 0; pc < len(tc.code); {
			op, n, target := decode(pc, tc.code[pc:], false)
			if n == 0 {
				t.Fatal(tc.code)
			}
			rows = append(rows, instruction{PC: pc, Op: op, Target: target, Bytes: fmt.Sprintf("% X", tc.code[pc:pc+n]), Note: "source"})
			pc += n
		}
		explainIdioms(rows, image)
		r := rows[tc.at]
		if r.Note != "source" || !strings.Contains(r.Idiom, tc.hint) || tc.hint == "" && r.Idiom != "" {
			t.Errorf("% X: %v", tc.code, r)
		}
		rows[tc.at].Op = "DB 0x00"
		rows[tc.at].Idiom = ""
		explainIdioms(rows, image)
		if rows[tc.at].Idiom != "" {
			t.Fatal("annotated data")
		}
	}
}
