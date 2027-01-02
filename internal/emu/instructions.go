package emu

// The low nibble 6..7 selects @Ri, and 8..15 selects Rn. Both address
// internal RAM even when @Ri points into its upper half.
func (c *CPU) ramAddr(op byte) byte {
	if op&8 == 0 {
		return c.Reg(op & 1)
	}
	return c.bank(op)
}

// Arithmetic and logic share source encodings #imm, direct, @Ri and Rn.
func (c *CPU) source(op byte) byte {
	switch op & 15 {
	case 4:
		return c.fetch()
	case 5:
		return c.Direct(c.fetch())
	default:
		return c.IRAM[c.ramAddr(op)]
	}
}

func (c *CPU) external(op byte) uint16 {
	if op&2 == 0 {
		return c.dptr()
	}
	// MOVX @Ri samples the upper address without an SFR read strobe.
	low := uint16(c.Reg(op & 1))
	if c.Device != nil {
		return uint16(c.Device.XPage())<<8 | low
	}
	if c.Target.Name == "" {
		return uint16(c.Direct(p2))<<8 | low
	}
	return uint16(c.Registers.XPage(&c.SFR))<<8 | low
}

func (c *CPU) arithmetic(op, a, b, cy byte) {
	var v byte
	if op&0xf0 == 0x90 { // SUBB
		v = a - b - cy
		c.flag(carry, uint16(a) < uint16(b)+uint16(cy))
		c.flag(aux, a&15 < b&15+cy)
		c.flag(overflow, (a^b)&(a^v)&0x80 != 0)
	} else { // ADD, ADDC
		if op&0x10 == 0 {
			cy = 0
		}
		v = a + b + cy
		c.flag(carry, uint16(a)+uint16(b)+uint16(cy) > 255)
		c.flag(aux, a&15+b&15+cy > 15)
		c.flag(overflow, (a^v)&(b^v)&0x80 != 0)
	}
	c.SetDirect(acc, v)
}

func logic(op, x, y byte) byte {
	switch op >> 4 {
	case 4:
		return x | y
	case 5:
		return x & y
	default:
		return x ^ y
	}
}

func (c *CPU) execute(op byte) {
	a := c.Direct(acc)
	cy := c.Direct(psw) >> 7

	if op&15 == 1 { // AJMP, ACALL use the page following the instruction.
		lo := c.fetch()
		target := c.PC&0xf800 | uint16(op&0xe0)<<3 | uint16(lo)
		if op&0x10 != 0 {
			c.call(target)
		} else {
			c.PC = target
		}
		return
	}
	switch op {
	case 0: // NOP
	case 0x02: // LJMP
		c.PC = c.word()
	case 0x12: // LCALL
		c.call(c.word())
	case 0x22, 0x32: // RET, RETI
		hi := c.pop()
		c.PC = uint16(hi)<<8 | uint16(c.pop())
		if op == 0x32 {
			if c.depth > 0 {
				c.depth--
				if c.Device != nil {
					c.Device.RETI()
				} else {
					c.Registers.RETI(&c.SFR)
				}
			}
			c.inhibit = true
		}
	case 0x03: // RR
		c.SetDirect(acc, a>>1|a<<7)
	case 0x13: // RRC
		c.flag(carry, a&1 != 0)
		c.SetDirect(acc, a>>1|cy<<7)
	case 0x23: // RL
		c.SetDirect(acc, a<<1|a>>7)
	case 0x33: // RLC
		c.flag(carry, a&0x80 != 0)
		c.SetDirect(acc, a<<1|cy)
	case 0x10, 0x20, 0x30: // JBC, JB, JNB
		bit := c.fetch()
		addr, mask := bitAddress(bit), byte(1<<(bit&7))
		v := c.Direct(addr)
		set := v&mask != 0
		if op == 0x10 && set {
			c.SetDirect(addr, v&^mask)
		}
		c.branch(set != (op == 0x30))
	case 0x40, 0x50, 0x60, 0x70, 0x80: // JC, JNC, JZ, JNZ, SJMP
		c.branch(op == 0x40 && cy != 0 || op == 0x50 && cy == 0 ||
			op == 0x60 && a == 0 || op == 0x70 && a != 0 || op == 0x80)
	case 0x42, 0x43, 0x52, 0x53, 0x62, 0x63: // ORL, ANL, XRL direct
		addr := c.fetch()
		v := a
		if op&1 != 0 {
			v = c.fetch()
		}
		c.SetDirect(addr, logic(op, c.Direct(addr), v))
	case 0x72, 0x82, 0xa0, 0xb0: // ORL, ANL C,bit or C,/bit
		v := c.bit(c.fetch())
		if op >= 0xa0 {
			v = !v
		}
		if op == 0x72 || op == 0xa0 {
			v = v || cy != 0
		} else {
			v = v && cy != 0
		}
		c.flag(carry, v)
	case 0x73: // JMP @A+DPTR
		c.PC = c.dptr() + uint16(a)
	case 0x83, 0x93: // MOVC
		base := c.PC
		if op == 0x93 {
			base = c.dptr()
		}
		c.SetDirect(acc, c.Code[base+uint16(a)])
	case 0x84: // DIV AB
		b := c.Direct(breg)
		c.flag(carry, false)
		c.flag(overflow, b == 0)
		// Leave the undefined quotient and remainder stable on zero.
		if b != 0 {
			c.SetDirect(acc, a/b)
			c.SetDirect(breg, a%b)
		}
	case 0x90: // MOV DPTR,#imm16
		c.setDPTR(c.word())
	case 0x92: // MOV bit,C
		c.setBit(c.fetch(), cy != 0)
	case 0xa2: // MOV C,bit
		c.flag(carry, c.bit(c.fetch()))
	case 0xa3: // INC DPTR
		c.setDPTR(c.dptr() + 1)
	case 0xa4: // MUL AB
		product := uint16(a) * uint16(c.Direct(breg))
		c.SetDirect(acc, byte(product))
		c.SetDirect(breg, byte(product>>8))
		c.flag(carry, false)
		c.flag(overflow, product > 255)
	case 0xb2: // CPL bit
		bit := c.fetch()
		addr := bitAddress(bit)
		c.SetDirect(addr, c.Direct(addr)^(1<<(bit&7)))
	case 0xc2, 0xd2: // CLR, SETB bit
		c.setBit(c.fetch(), op == 0xd2)
	case 0xb3, 0xc3, 0xd3: // CPL, CLR, SETB C
		c.flag(carry, op == 0xd3 || op == 0xb3 && cy == 0)
	case 0xc0: // PUSH direct increments SP before reading the operand.
		addr := c.fetch()
		s := c.Direct(sp) + 1
		c.SetDirect(sp, s)
		c.write(s, c.Direct(addr))
	case 0xc4: // SWAP
		c.SetDirect(acc, a<<4|a>>4)
	case 0xd0: // POP direct decrements SP before writing the destination.
		addr := c.fetch()
		c.SetDirect(addr, c.pop())
	case 0xd4: // DA A. Carry from either correction is sticky.
		sum := uint16(a)
		if a&15 > 9 || c.Direct(psw)&aux != 0 {
			sum += 6
		}
		if sum >= 0xa0 || cy != 0 {
			sum += 0x60
		}
		c.SetDirect(acc, byte(sum))
		c.flag(carry, cy != 0 || sum > 255)
	case 0xd6, 0xd7: // XCHD A,@Ri
		addr := c.Reg(op & 1)
		b := c.IRAM[addr]
		c.write(addr, b&0xf0|a&15)
		c.SetDirect(acc, a&0xf0|b&15)
	case 0xe0, 0xe2, 0xe3: // MOVX A,@DPTR or @Ri
		c.SetDirect(acc, c.XRAM[c.external(op)])
	case 0xf0, 0xf2, 0xf3: // MOVX @DPTR or @Ri,A
		c.XRAM[c.external(op)] = a
	default:
		c.group(op, a, cy)
	}
}

// Opcode families with register, indirect and direct operand variants.
func (c *CPU) group(op, a, cy byte) {
	mode := op & 15
	switch op >> 4 {
	case 0, 1: // INC, DEC
		delta := byte(1)
		if op >= 0x10 {
			delta = 255
		}
		switch mode {
		case 4:
			c.SetDirect(acc, a+delta)
		case 5:
			addr := c.fetch()
			c.SetDirect(addr, c.Direct(addr)+delta)
		default:
			addr := c.ramAddr(op)
			c.write(addr, c.IRAM[addr]+delta)
		}
	case 2, 3, 9:
		c.arithmetic(op, a, c.source(op), cy)
	case 4, 5, 6:
		c.SetDirect(acc, logic(op, a, c.source(op)))
	case 7: // MOV dst,#imm
		switch mode {
		case 4:
			c.SetDirect(acc, c.fetch())
		case 5:
			addr := c.fetch()
			c.SetDirect(addr, c.fetch())
		default:
			c.write(c.ramAddr(op), c.fetch())
		}
	case 8: // MOV direct,src encodes the source first.
		v := c.source(op)
		c.SetDirect(c.fetch(), v)
	case 10: // MOV @Ri or Rn,direct
		c.write(c.ramAddr(op), c.Direct(c.fetch()))
	case 11: // CJNE
		x, y := a, c.fetch()
		if mode == 5 {
			y = c.Direct(y)
		} else if mode >= 6 {
			x = c.IRAM[c.ramAddr(op)]
		}
		c.flag(carry, x < y)
		c.branch(x != y)
	case 12: // XCH
		if mode == 5 {
			addr := c.fetch()
			b := c.Direct(addr)
			c.SetDirect(addr, a)
			c.SetDirect(acc, b)
		} else {
			addr := c.ramAddr(op)
			b := c.IRAM[addr]
			c.write(addr, a)
			c.SetDirect(acc, b)
		}
	case 13: // DJNZ
		addr := c.bank(op)
		if mode == 5 {
			addr = c.fetch()
		}
		v := c.Direct(addr) - 1
		c.SetDirect(addr, v)
		c.branch(v != 0)
	case 14: // CLR A, MOV A,src
		if mode == 4 {
			c.SetDirect(acc, 0)
		} else {
			c.SetDirect(acc, c.source(op))
		}
	case 15: // CPL A, MOV dst,A
		switch mode {
		case 4:
			c.SetDirect(acc, ^a)
		case 5:
			c.SetDirect(c.fetch(), a)
		default:
			c.write(c.ramAddr(op), a)
		}
	}
}
