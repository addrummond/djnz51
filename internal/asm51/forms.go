// Package asm51 describes classic 8051 operand forms shared by inline
// assembly and the listing decoder.
package asm51

import "strings"

// % is a direct address, ^ a bit address, ! an immediate byte, #16 a
// big-endian immediate and ~ a relative displacement. MOV direct,direct
// encodes its source first. Absolute jumps and calls belong to the linker.
var forms = [256]string{
	0x00: "NOP", 0x03: "RR A", 0x04: "INC A", 0x05: "INC %", 0x06: "INC @R0", 0x07: "INC @R1",
	0x10: "JBC ^, ~", 0x13: "RRC A", 0x14: "DEC A", 0x15: "DEC %", 0x16: "DEC @R0", 0x17: "DEC @R1",
	0x20: "JB ^, ~", 0x22: "RET", 0x23: "RL A",
	0x30: "JNB ^, ~", 0x32: "RETI", 0x33: "RLC A",
	0x40: "JC ~", 0x42: "ORL %, A", 0x43: "ORL %, !",
	0x50: "JNC ~", 0x52: "ANL %, A", 0x53: "ANL %, !",
	0x60: "JZ ~", 0x62: "XRL %, A", 0x63: "XRL %, !",
	0x70: "JNZ ~", 0x72: "ORL C, ^", 0x73: "JMP @A+DPTR", 0x74: "MOV A, !", 0x75: "MOV %, !", 0x76: "MOV @R0, !", 0x77: "MOV @R1, !",
	0x80: "SJMP ~", 0x82: "ANL C, ^", 0x83: "MOVC A, @A+PC", 0x84: "DIV AB", 0x85: "MOV %, %", 0x86: "MOV %, @R0", 0x87: "MOV %, @R1",
	0x90: "MOV DPTR, #16", 0x92: "MOV ^, C", 0x93: "MOVC A, @A+DPTR",
	0xa0: "ORL C, /^", 0xa2: "MOV C, ^", 0xa3: "INC DPTR", 0xa4: "MUL AB", 0xa6: "MOV @R0, %", 0xa7: "MOV @R1, %",
	0xb0: "ANL C, /^", 0xb2: "CPL ^", 0xb3: "CPL C", 0xb4: "CJNE A, !, ~", 0xb5: "CJNE A, %, ~", 0xb6: "CJNE @R0, !, ~", 0xb7: "CJNE @R1, !, ~",
	0xc0: "PUSH %", 0xc2: "CLR ^", 0xc3: "CLR C", 0xc4: "SWAP A", 0xc5: "XCH A, %", 0xc6: "XCH A, @R0", 0xc7: "XCH A, @R1",
	0xd0: "POP %", 0xd2: "SETB ^", 0xd3: "SETB C", 0xd4: "DA A", 0xd5: "DJNZ %, ~", 0xd6: "XCHD A, @R0", 0xd7: "XCHD A, @R1",
	0xe0: "MOVX A, @DPTR", 0xe2: "MOVX A, @R0", 0xe3: "MOVX A, @R1", 0xe4: "CLR A", 0xe5: "MOV A, %", 0xe6: "MOV A, @R0", 0xe7: "MOV A, @R1",
	0xf0: "MOVX @DPTR, A", 0xf2: "MOVX @R0, A", 0xf3: "MOVX @R1, A", 0xf4: "CPL A", 0xf5: "MOV %, A", 0xf6: "MOV @R0, A", 0xf7: "MOV @R1, A",
}

func init() {
	for high, op := range map[int]string{2: "ADD", 3: "ADDC", 4: "ORL", 5: "ANL", 6: "XRL", 9: "SUBB"} {
		for i, arg := range []string{"!", "%", "@R0", "@R1"} {
			forms[high*16+4+i] = op + " A, " + arg
		}
	}
	for high, pattern := range []string{"INC R?", "DEC R?", "ADD A, R?", "ADDC A, R?", "ORL A, R?", "ANL A, R?", "XRL A, R?", "MOV R?, !", "MOV %, R?", "SUBB A, R?", "MOV R?, %", "CJNE R?, !, ~", "XCH A, R?", "DJNZ R?, ~", "MOV A, R?", "MOV R?, A"} {
		for j := 0; j < 8; j++ {
			forms[high*16+8+j] = strings.ReplaceAll(pattern, "?", string(rune('0'+j)))
		}
	}
}
func Form(op byte) string { return forms[op] }
