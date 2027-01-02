package emu

import (
	"math/bits"
	"slices"
	"testing"
)

func steps(t *testing.T, c *CPU, n int) {
	t.Helper()
	for range n {
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
	}
}

// Machine cycles by opcode, including the asymmetry of MOV C,bit and MOV bit,C.
// Timing is independent of the outcome of a conditional branch.
func TestOpcodeCycles(t *testing.T) {
	timings := [16]string{
		"1221111111111111", "2221111111111111",
		"2221111111111111", "2221111111111111",
		"2212111111111111", "2212111111111111",
		"2212111111111111", "2222121111111111",
		"2222422222222222", "2222111111111111",
		"2212402222222222", "2211222222222222",
		"2211111111111111", "2211121122222222",
		"2222111111111111", "2222111111111111",
	}
	var c CPU
	for op := range 256 {
		want := uint64(timings[op/16][op%16] - '0')
		for _, v := range []byte{0, 1, 255} {
			c.Reset()
			c.SetDirect(acc, v)
			c.SetDirect(psw, v)
			c.Code[0], c.Code[1], c.Code[2] = byte(op), v, v
			err := c.Step()
			if (err != nil) != (op == 0xa5) || op == 0xa5 && c.PC != 0 || c.Cycles != want {
				t.Fatalf("%02X: PC=%04X, cycles=%d (want %d), error=%v", op, c.PC, c.Cycles, want, err)
			}
		}
	}
}

func TestArithmeticFlags(t *testing.T) {
	var c CPU
	for _, op := range []byte{0x24, 0x34, 0x94} {
		c.Code[0] = op
		for a := range 256 {
			for b := range 256 {
				c.Code[1] = byte(b)
				for cy := range 2 {
					c.PC = 0
					c.SetDirect(acc, byte(a))
					c.SetDirect(psw, 0x7f|byte(cy<<7))
					if err := c.Step(); err != nil {
						t.Fatal(err)
					}
					sign, in := 1, cy
					if op == 0x24 {
						in = 0
					}
					if op == 0x94 {
						sign = -1
					}
					full := a + sign*(b+in)
					low := a%16 + sign*(b%16+in)
					signed := int(int8(a)) + sign*(int(int8(b))+in)
					flags := byte(0x3a | bits.OnesCount8(byte(full))%2)
					if full < 0 || full > 255 {
						flags |= 0x80
					}
					if low < 0 || low > 15 {
						flags |= 0x40
					}
					if signed < -128 || signed > 127 {
						flags |= 4
					}
					if c.Direct(acc) != byte(full) || c.Direct(psw) != flags {
						t.Fatalf("op %02X A=%02X src=%02X C=%d: A=%02X PSW=%02X, want %02X %02X", op, a, b, cy, c.Direct(acc), c.Direct(psw), byte(full), flags)
					}
				}
			}
		}
	}
}

func TestPackedDecimal(t *testing.T) {
	pack := func(n int) byte { return byte((n/10)<<4 | n%10) }
	var c CPU
	c.Code[0], c.Code[2] = 0x34, 0xd4 // ADDC A,#xx then DA A
	for a := range 100 {
		for b := range 100 {
			for cy := range 2 {
				c.PC = 0
				c.Code[1] = pack(b)
				c.SetDirect(acc, pack(a))
				c.SetDirect(psw, byte(cy<<7))
				steps(t, &c, 2)
				total := a + b + cy
				if c.Direct(acc) != pack(total%100) || int(c.Direct(psw)>>7) != total/100 {
					t.Fatalf("%d+%d+%d: A=%02X PSW=%02X", a, b, cy, c.Direct(acc), c.Direct(psw))
				}
			}
		}
	}
}

func TestMultiplyDivide(t *testing.T) {
	var c CPU
	for a := range 256 {
		for b := range 256 {
			for _, op := range []byte{0x84, 0xa4} {
				c.PC = 0
				c.Code[0] = op
				c.SetDirect(acc, byte(a))
				c.SetDirect(breg, byte(b))
				c.SetDirect(psw, 0xff)
				if err := c.Step(); err != nil {
					t.Fatal(err)
				}
				lo, hi, ov := byte(a*b), byte(a*b>>8), a*b > 255
				if op == 0x84 {
					ov = b == 0
					if b != 0 {
						lo, hi = byte(a/b), byte(a%b)
					}
				}
				if (op == 0xa4 || b != 0) && (c.Direct(acc) != lo || c.Direct(breg) != hi) ||
					c.Direct(psw)&0xfa != 0x7a || (c.Direct(psw)&4 != 0) != ov {
					t.Fatalf("op %02X A=%02X B=%02X: A=%02X B=%02X PSW=%02X", op, a, b, c.Direct(acc), c.Direct(breg), c.Direct(psw))
				}
			}
		}
	}
}

func TestMemorySpaces(t *testing.T) {
	var c CPU
	calls := []byte{}
	c.OnWrite = func(addr, value byte) {
		if c.IRAM[addr] != value {
			t.Fatal("observer saw stale value")
		}
		calls = append(calls, addr)
	}
	copy(c.Code[:], []byte{
		0x75, 0xd0, 0x18, // select bank 3
		0x78, 0xe0, // R0 contains the indirect address of upper RAM
		0x76, 0x5a, // MOV @R0,#5a
		0x74, 0x2c, // MOV A,#2c
		0xd6,       // XCHD A,@R0
		0xd2, 0x7f, // SETB internal RAM bit 127
		0xd2, 0xe7, // SETB ACC.7
		0x75, 0xa0, 0x12, // P2=12
		0xf2,             // MOVX @R0,A
		0x90, 0x12, 0xe0, // DPTR=12E0
		0xe4, 0xe0, // CLR A and reload from XRAM
		0x85, 0xe0, 0x60, // MOV 60h,ACC
		0xf5, 0x60, // store the same byte again
	})
	c.Reset()
	steps(t, &c, 14)
	if c.IRAM[0] != 0 || c.Reg(0) != 0xe0 || c.IRAM[0xe0] != 0x5c || c.IRAM[0x2f] != 0x80 ||
		c.Direct(acc) != 0xaa || c.XRAM[0x12e0] != 0xaa || c.IRAM[0x60] != 0xaa {
		t.Fatalf("IRAM=%x A=%02X XRAM=%02X", c.IRAM, c.Direct(acc), c.XRAM[0x12e0])
	}
	if !slices.Equal(calls, []byte{24, 0xe0, 0xe0, 0x2f, 0x60, 0x60}) {
		t.Fatal(calls)
	}
	c.Reset()
	if c.Direct(sp) != 7 || c.Direct(p2) != 0xff || c.Direct(acc) != 0 || c.PC != 0 || c.Cycles != 0 ||
		c.Code[0] != 0x75 || c.IRAM[0x60] != 0xaa || c.XRAM[0x12e0] != 0xaa {
		t.Fatal("incorrect reset state")
	}
}

func TestStackAndAddressWrap(t *testing.T) {
	var c CPU
	c.Reset()
	c.PC = 0x7fe
	c.SetDirect(sp, 0xfe)
	c.Code[0x7fe], c.Code[0x7ff] = 0xf1, 0x23 // ACALL across page boundary
	c.Code[0xf23] = 0x22
	steps(t, &c, 1)
	if c.PC != 0xf23 || c.Direct(sp) != 0 || c.IRAM[0xff] != 0 || c.IRAM[0] != 8 {
		t.Fatal("ACALL")
	}
	steps(t, &c, 1)
	if c.PC != 0x800 || c.Direct(sp) != 0xfe {
		t.Fatal("RET")
	}
	c.SetDirect(sp, 7)
	copy(c.Code[0x800:], []byte{0xc0, 0x81, 0xd0, 0x81})
	steps(t, &c, 1)
	if c.IRAM[8] != 8 {
		t.Fatal("PUSH SP")
	}
	c.IRAM[8] = 0x66
	steps(t, &c, 1)
	if c.Direct(sp) != 0x66 {
		t.Fatal("POP SP")
	}
	c.PC = 0xffff
	c.SetDirect(acc, 2)
	c.Code[0xffff], c.Code[2] = 0x83, 0x91 // MOVC A,@A+PC
	steps(t, &c, 1)
	if c.PC != 0 || c.Direct(acc) != 0x91 {
		t.Fatal("MOVC wrapped PC")
	}
	c.Code[0], c.Code[1] = 0x80, 0xfb // SJMP -5
	steps(t, &c, 1)
	if c.PC != 0xfffd {
		t.Fatal("relative jump")
	}
}

// P follows the accumulator at instruction boundaries, including after
// software writes PSW or the bit itself.
func TestParityWrites(t *testing.T) {
	var c CPU
	copy(c.Code[:], []byte{
		0x74, 7, // MOV A,#7
		0x75, 0xd0, 0x80, // MOV PSW,#80h
		0xc2, 0xd0, // CLR P
		0xd2, 0xe7, // SETB ACC.7
		0xd2, 0xd0, // SETB P
	})
	for i, want := range []byte{1, 0x81, 0x81, 0x80, 0x80} {
		steps(t, &c, 1)
		if c.Direct(psw) != want {
			t.Fatalf("step %d: PSW=%02X, want %02X", i, c.Direct(psw), want)
		}
	}
}

func TestInterruptSources(t *testing.T) {
	for _, test := range []struct{ src, reg, request, remaining byte }{
		{0, tcon, 3, 1}, {0, tcon, 2, 2},
		{1, tcon, 0x20, 0},
		{2, tcon, 12, 4}, {2, tcon, 8, 8},
		{3, tcon, 0x80, 0},
		{4, scon, 1, 1}, {4, scon, 2, 2},
	} {
		var c CPU
		c.Reset()
		c.SetDirect(test.reg, test.request)
		c.SetDirect(ie, 1<<test.src)
		c.PC = 0x1233
		steps(t, &c, 1)
		if c.Interrupt || c.PC != 0x1234 {
			t.Fatal("EA masked")
		}
		c.SetDirect(ie, 0x80|1<<test.src)
		steps(t, &c, 1)
		if !c.Interrupt || c.PC != uint16(3+test.src*8) || c.IRAM[8] != 0x34 || c.IRAM[9] != 0x12 ||
			c.Direct(test.reg) != test.remaining || c.Cycles != 3 {
			t.Fatalf("source %+v: PC=%04X stack=%x request=%02X", test, c.PC, c.IRAM[8:10], c.Direct(test.reg))
		}
		c.Code[c.PC] = 0x32
		steps(t, &c, 1)
		if c.Interrupt || c.PC != 0x1234 || c.Direct(sp) != 7 || c.Cycles != 5 {
			t.Fatal("RETI")
		}
	}
}

func TestPriorityAndDeferral(t *testing.T) {
	var c CPU
	c.Reset()
	c.PC = 0x100
	c.SetDirect(tcon, 0x23)                                          // INT0 and Timer 0 both pending
	copy(c.Code[0x100:], []byte{0x75, ie, 0x8f, 0xd2, ip + 3, 0x04}) // MOV IE,#8F, SETB PT1, INC A
	c.Code[3], c.Code[4], c.Code[5] = 0x04, 0x04, 0x32
	c.Code[27] = 0x32
	check := func(pc uint16, irq bool) {
		t.Helper()
		steps(t, &c, 1)
		if c.PC != pc || c.Interrupt != irq {
			t.Fatalf("PC=%04X interrupt=%t, want %04X %t", c.PC, c.Interrupt, pc, irq)
		}
	}
	check(0x103, false)
	check(0x105, false) // IE write defers acceptance
	check(0x106, false) // IP write also defers
	check(3, true)      // fixed polling order favors INT0
	check(4, false)     // Timer 0 cannot interrupt at equal priority
	c.SetDirect(tcon, 0xa0)
	check(27, true) // Timer 1 preempts INT0
	c.SetDirect(tcon, 0xa0)
	check(4, false) // high-priority source cannot preempt itself
	check(5, false) // RETI guarantees one instruction
	check(27, true)
	check(5, false)
	check(0x106, false) // resume foreground
	check(0x107, false)
	check(11, true)
	if c.Direct(acc) != 3 || c.Direct(sp) != 9 {
		t.Fatal("lost state across nested interrupts")
	}
}

func TestRETLeavesInterruptInService(t *testing.T) {
	var c CPU
	c.Reset()
	c.SetDirect(ie, 0x90)
	c.SetDirect(scon, 3)
	c.Code[35] = 0x22
	steps(t, &c, 5)
	if c.PC != 3 || c.Direct(sp) != 7 {
		t.Fatal("RET incorrectly released in-service latch")
	}
	c.Reset()
	c.SetDirect(ie, 0x90)
	c.SetDirect(scon, 3)
	steps(t, &c, 1)
	if c.PC != 35 || !c.Interrupt {
		t.Fatal("reset did not clear in-service latch")
	}
}

func TestJumpAndClearBit(t *testing.T) {
	var c CPU
	copy(c.Code[:], []byte{0x10, 0x35, 0xfd}) // JBC 26h.5, self
	c.IRAM[0x26] = 0xff
	writes := 0
	c.OnWrite = func(addr, value byte) { writes++ }
	steps(t, &c, 1)
	if c.PC != 0 || c.IRAM[0x26] != 0xdf || writes != 1 {
		t.Fatal("set bit")
	}
	steps(t, &c, 1)
	if c.PC != 3 || c.IRAM[0x26] != 0xdf || writes != 1 {
		t.Fatal("clear bit")
	}
}

// MOVC and JMP use 16-bit sums. In particular, seed 160 reads code at
// FF88 + CC = 0054, even when the instruction itself is far from the wrap.
func TestIndexedWrap(t *testing.T) {
	for _, op := range []byte{0x73, 0x83, 0x93} {
		for _, base := range []uint16{0xff33, 0xff34, 0xff88} {
			var c CPU
			c.Reset()
			c.PC = 0x84d9
			if op == 0x83 {
				c.PC = base - 1
			}
			c.setDPTR(base)
			c.SetDirect(acc, 0xcc)
			c.Code[c.PC] = op
			addr := base + 0xcc
			c.Code[addr] = 0xa5
			wantPC, wantA := c.PC+1, byte(0xa5)
			if op == 0x73 {
				wantPC, wantA = addr, 0xcc
			}
			steps(t, &c, 1)
			if c.PC != wantPC || c.Direct(acc) != wantA || c.dptr() != base {
				t.Fatalf("op %02x base %04x: PC %04x A %02x DPTR %04x", op, base, c.PC, c.Direct(acc), c.dptr())
			}
		}
	}
}

type bitAccessBus struct {
	sample byte
	reads  int
	writes []byte
}

func (b *bitAccessBus) ReadSFR(addr, value byte) byte {
	if addr == 0x88 {
		b.reads++
		return b.sample
	}
	return value
}

func (b *bitAccessBus) WriteSFR(addr, old, value byte) {
	if addr == 0x88 {
		b.writes = append(b.writes, value)
	}
}

func TestBitReadModifyWrite(t *testing.T) {
	for _, tc := range []struct {
		op, sample byte
		writes     []byte
		pc         uint16
	}{
		{0xb2, 0xaa, []byte{0xab}, 2},
		{0xb2, 0xab, []byte{0xaa}, 2},
		{0x10, 0xab, []byte{0xaa}, 5},
		{0x10, 0xaa, nil, 3},
	} {
		bus := &bitAccessBus{sample: tc.sample}
		c := CPU{Bus: bus}
		c.Reset()
		c.Code[0], c.Code[1], c.Code[2] = tc.op, 0x88, 2
		steps(t, &c, 1)
		if bus.reads != 1 || !slices.Equal(bus.writes, tc.writes) || c.PC != tc.pc {
			t.Errorf("opcode %02x sample %02x: reads=%d writes=%x PC=%d, want 1, %x, %d", tc.op, tc.sample, bus.reads, bus.writes, c.PC, tc.writes, tc.pc)
		}
	}
}
