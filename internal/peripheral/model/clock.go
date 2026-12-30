package model

import "encoding/binary"

// Clock models oscillator startup, Timer 0, Timer 1 mode 2, UART0 and Timer 2.
// All counters advance in SYSCLKs, including interrupt entry cycles.
type Clock struct {
	c                     *[128]byte
	hfo, clk              uint64
	frac0, timer1, timer2 int
	Timer2Low             byte
	tx, stop, rx          int // Timer 1 overflows (two per bit)
	data, received        byte
	input                 []byte
	Transmit              func(byte)
}

const never = ^uint64(0)

func (s *Clock) Reset(c *[128]byte) {
	*s = Clock{Timer2Low: 0xcc, c: c, hfo: never, clk: never, Transmit: s.Transmit}
}

func (s *Clock) Next() uint64 { return min(s.hfo, s.clk) }
func (s *Clock) Ready(now uint64) {
	if now >= s.hfo {
		s.hfo = never
		s.c[0xb2-128] |= 64
	}
	if now >= s.clk {
		s.clk = never
		s.c[0xa9-128] |= 128
	}
}

func (s *Clock) Write(a, v byte, now uint64) {
	switch a {
	case 0xb2:
		s.c[a-128] = v &^ 64
		s.hfo = never
		if v&128 != 0 {
			s.hfo = now + 24
		}
	case 0xa9:
		s.c[a-128] = v & 127
		s.clk = now + 4
	case 0x99:
		// SBUF0 has separate receive and transmit registers. TI rises
		// at the stop bit. A following byte must wait out that bit.
		s.c[a-128] = s.received
		s.data = v
		s.tx = 18 + s.stop
		if s.c[0x98-128]&128 != 0 {
			s.tx += 2
		}
		s.stop = 0
	}
}

// QueueInput feeds 8-bit UART0 frames once the receiver is enabled.
func (s *Clock) QueueInput(b byte) { s.input = append(s.input, b) }

func (s *Clock) uart(overflows int) {
	r := s.c
	if s.tx > 0 {
		s.tx -= overflows
		if s.tx <= 0 {
			s.stop = max(0, 2+s.tx)
			s.tx = 0
			r[0x98-128] |= 2
			if s.Transmit != nil {
				s.Transmit(s.data)
			}
		}
	} else {
		s.stop = max(0, s.stop-overflows)
	}
	if r[0x98-128]&0x90 != 0x10 {
		s.rx = 0
		return
	}
	if len(s.input) == 0 {
		return
	}
	s.rx += overflows
	for s.rx >= 20 && len(s.input) > 0 {
		s.rx -= 20
		if r[0x98-128]&1 == 0 {
			s.received = s.input[0]
			r[0x99-128] = s.received
			r[0x98-128] |= 5 // RI and RB8 (valid stop bit)
		}
		s.input = s.input[1:]
	}
	if len(s.input) == 0 {
		s.rx = 0
	}
}

func (s *Clock) timer1Divisor() int {
	r := s.c
	if r[0x88-128]&64 == 0 || r[0x89-128]&0xf0 != 0x20 {
		return 0
	}
	if r[0x8e-128]&8 != 0 {
		return 1
	}
	return [4]int{12, 4, 48, 0}[r[0x8e-128]&3]
}

func (s *Clock) Advance(n int) {
	s.timer0(n)
	r := s.c
	if div := s.timer1Divisor(); div != 0 {
		s.timer1 += n
		v := int(r[0x8b-128]) + s.timer1/div
		s.timer1 %= div
		if v >= 256 {
			reload := int(r[0x8d-128])
			s.uart(1 + (v-256)/(256-reload))
			v = reload + (v-256)%(256-reload)
			r[0x88-128] |= 128
		}
		r[0x8b-128] = byte(v)
	}
	s.Timer(0xc8, s.Timer2Low, 0xca, 16, &s.timer2, n)
}

// Timer advances an auto-reloading Timer 2 or 3. Return the remaining
// SYSCLKs after an overflow for peripherals triggered by that edge.
func (s *Clock) Timer(cn, lo, reload, mask byte, frac *int, n int) (int, bool) {
	r := s.c
	f := r[cn-128]
	if f&4 == 0 {
		return 0, false
	}
	slow := r[0x8e-128]&mask == 0
	if slow {
		if f&1 != 0 {
			return 0, false
		}
		n += *frac
		*frac = n % 12
		n /= 12
	}
	if n == 0 {
		return 0, false
	}
	b := r[lo-128:]
	v := int(binary.LittleEndian.Uint16(b))
	if int(byte(v))+n >= 256 {
		r[cn-128] |= 64
	}
	after, overflow := 0, false
	if f&8 != 0 {
		if n >= 256-int(byte(v)) {
			n -= 256 - int(byte(v))
			v = v&0xff00 | int(r[reload-128])
			n %= 256 - int(byte(v))
		}
	} else if v+n >= 65536 {
		r[cn-128] |= 128
		n -= 65536 - v
		after, overflow = n, true
		if slow {
			after = n*12 + *frac
		}
		v = int(binary.LittleEndian.Uint16(r[reload-128:]))
		n %= 65536 - v
	}
	binary.LittleEndian.PutUint16(b, uint16(v+n))
	return after, overflow
}

// timer0 returns the clocks until the next overflow and advances by n
// clocks. Only the internal counter in modes 1 and 2 is modeled.
func (s *Clock) timer0(n int) int {
	r := s.c
	mode := r[0x89-128] & 15
	if r[0x88-128]&16 == 0 || (mode != 1 && mode != 2) {
		return 0
	}
	div := 1
	if ck := r[0x8e-128]; ck&4 == 0 {
		div = [4]int{12, 4, 48, 0}[ck&3]
		if div == 0 {
			return 0
		}
	}
	lo, hi := &r[0x8a-128], &r[0x8c-128]
	count, limit, reload := int(*lo), 256, int(*hi)
	if mode == 1 {
		count += int(*hi) << 8
		limit, reload = 65536, 0
	}
	if n != 0 {
		s.frac0 += n
		count += s.frac0 / div
		s.frac0 %= div
		if count >= limit {
			r[0x88-128] |= 32
			count = reload + (count-limit)%(limit-reload)
		}
		*lo = byte(count)
		if mode == 1 {
			*hi = byte(count >> 8)
		}
	}
	return (limit-count)*div - s.frac0
}
