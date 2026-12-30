package asm51

import (
	"bytes"
	"strings"
	"testing"
)

func TestEncoding(t *testing.T) {
	for _, tc := range []struct {
		text string
		data []byte
	}{
		{"mov P1,ACC ; direct source first", []byte{0x85, 0xe0, 0x90}},
		{"mov dptr,#1234h", []byte{0x90, 0x12, 0x34}},
		{"ORL C,/P1.7", []byte{0xa0, 0x97}},
		{"XCHD A,@R1", []byte{0xd7}},
		{"here: DJNZ R3,here", []byte{0xdb, 0xfe}},
		{"CJNE A,#-1,end\nNOP\nend:", []byte{0xb4, 0xff, 1, 0}},
		{"MOVX @R1,A\nMOVX A,@R1", []byte{0xf3, 0xe3}},
		{"MOV C,ACC.7\nMOV B.0,C", []byte{0xa2, 0xe7, 0x92, 0xf0}},
	} {
		block, err := Bind(tc.text, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		var got []byte
		for _, row := range block.Rows {
			got = append(got, row.Bytes...)
		}
		if !bytes.Equal(got, tc.data) {
			t.Errorf("%s = %x want %x", tc.text, got, tc.data)
		}
	}
}

func TestInstructionForms(t *testing.T) {
	for op, pattern := range forms {
		if pattern == "" || op == 0x22 || op == 0x32 || op == 0x73 || op == 0xc0 || op == 0xd0 {
			continue
		}
		line := strings.NewReplacer("%", "0x90", "^", "0x91", "!", "#42", "#16", "#1234", "~", "here").Replace(pattern)
		b, err := Bind("here: "+line, nil, nil)
		if err != nil {
			t.Errorf("%02X %s: %v", op, line, err)
			continue
		}
		data := b.Rows[0].Bytes
		_, n, target := Decode(0, data)
		if int(data[0]) != op || n != len(data) || strings.Contains(pattern, "~") && target != 0 {
			t.Errorf("%02X %s encoded % X length %d target %d", op, line, data, n, target)
		}
	}
}

func TestRejectUnsafeAssembly(t *testing.T) {
	for _, s := range []string{"", "ORG 0", "DB 0", "ret", "RETI", "LCALL f", "AJMP f", "JMP @A+DPTR", "PUSH ACC", "POP B", "MOV 0x81,A", "INC 0xd0", "SETB 0xd3", "MOV 0x20,#1", "MOV A,#256", "MOV A,@R2", "SJMP missing", "x: nop\nx:nop", "SJMP end\n" + strings.Repeat("NOP\n", 128) + "end:", "MOV A,%[missing]", "MOV A,%4"} {
		if _, err := Bind(s, nil, nil); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}
