// Package model implements the peripheral logic compiled into the TinyGo guests.
package model

import "encoding/binary"

const Hz = 24500000

// Pins callbacks run on the simulation thread. ADC returns a ten-bit
// result and Sense returns a raw conversion in CS0DH:CS0DL units.
type Pins struct {
	ADC     func(channel byte) uint16
	Sense   func(channel byte) uint16
	Port    func(addr, value byte)
	Address func(address byte) bool
	Send    func(value byte) bool
	Stop    func()
}

type Machine struct {
	clock                    Clock
	bb3                      bool
	sfr                      *[128]byte
	pins                     Pins
	now, adc, cs, bus, alarm uint64
	rtc                      [16]byte
	epoch, alarmEnd          uint64
	timer3                   int
	phase                    byte
	sleep                    byte
	latched                  byte
	latch                    bool
	Events                   uint64
}

func (m *Machine) Reset(sfr *[128]byte, p Pins, tx func(byte), bb3 bool) {
	*m = Machine{sfr: sfr, pins: p, adc: never, cs: never, bus: never, alarm: never}
	m.clock.Reset(sfr)
	m.clock.Transmit = tx
	m.bb3 = bb3
	if bb3 {
		m.clock.Timer2Low = 0xce
	}
}
func (m *Machine) SFR(a byte) byte      { return m.sfr[a-128] }
func (m *Machine) set(a, v byte)        { m.sfr[a-128] = v }
func (m *Machine) word(a byte) uint16   { return binary.LittleEndian.Uint16(m.sfr[a-128:]) }
func (m *Machine) put(a byte, v uint16) { binary.LittleEndian.PutUint16(m.sfr[a-128:], v) }
func (m *Machine) Sleep() byte          { return m.sleep }
func (m *Machine) Next() uint64         { return min(m.adc, m.cs, m.bus, m.alarm, m.clock.Next()) }
func (m *Machine) ReadSFR(a, v byte) byte {
	switch a {
	case 0x94:
		m.latched = m.SFR(0x95)
		m.latch = true
	case 0x95:
		if m.latch {
			m.latch = false
			return m.latched
		}
	}
	if a == 0xad && m.SFR(0xac)&64 != 0 {
		m.selectRTC(m.SFR(0xac) + 1)
	}
	return v
}
func (m *Machine) WriteSFR(a, old, v byte) {
	if m.bb3 {
		switch a {
		case 0x80, 0x90, 0xa9, 0x99:
		default:
			return
		}
	}
	switch a {
	case 0x80, 0x90:
		if m.pins.Port != nil {
			m.pins.Port(a, v)
		}
	case 0xb2, 0xa9, 0x99:
		m.clock.Write(a, v, m.now)
	case 0xac:
		m.selectRTC(v)
	case 0xad:
		m.writeRTC(v)
	case 0xb5:
		if v&32 != 0 {
			m.set(a, 0)
		}
		m.sleep = v & 0xc0
	case 0xc0:
		if v&1 == 0 && old&1 != 0 && v&16 != 0 {
			if m.pins.Stop != nil {
				m.pins.Stop()
			}
			m.phase = 0
			m.bus = never
			m.set(a, 0)
			m.set(0xc1, m.SFR(0xc1)&^32)
		} else if v&1 == 0 && (v&32 != 0 || old&1 != 0) && m.SFR(0xc1)&128 != 0 && m.SFR(0xc8)&4 != 0 {
			period := 256 - int(m.SFR(0xca))
			if m.SFR(0xc8)&8 == 0 {
				period = 65536 - int(m.word(0xca))
			}
			if m.SFR(0x8e)&16 == 0 {
				period *= 12
			}
			clocks := 27
			if v&32 != 0 {
				m.phase = 1
				clocks = 3
				m.set(0xc1, m.SFR(0xc1)|32)
			}
			m.bus = m.now + uint64(period*clocks)
		}
	case 0xc1:
		if v&128 == 0 {
			m.bus = never
			m.phase = 0
		}
	case 0xe8:
		if v&0x90 != 0x90 {
			m.adc = never
		} else if v&7 == 0 {
			m.startADC(m.now)
		}
	case 0xb0:
		if v&128 == 0 {
			m.cs = never
		} else if m.cs == never && (v&16 != 0 || m.SFR(0xaa)&0x70 == 0x70) {
			m.startSense()
		}
	}
}

// ADCCompletion returns the exact conversion tick during a Pins.ADC callback.
// The CPU can finish its current instruction a few clocks later.
func (m *Machine) ADCCompletion() uint64 { return m.adc }

func (m *Machine) startADC(at uint64) {
	if m.adc != never {
		return
	}
	cf := m.SFR(0x97)
	m.adc = at + (12+uint64(cf&2)*2)*(1+uint64(cf>>3))
	m.set(0xe8, m.SFR(0xe8)|16)
}

func (m *Machine) rtcHz() uint64 {
	if m.rtc[5]&64 != 0 {
		return 32768
	}
	return 65536
}
func (m *Machine) selectRTC(v byte) {
	i := v & 15
	m.set(0xac, v&127)
	if v&128 == 0 && v&64 == 0 {
		return
	}
	x := m.rtc[i]
	switch i {
	case 4:
		x &^= 7
		if m.now < m.alarmEnd {
			x |= 4
		}
	case 5:
		if m.rtc[4]&128 != 0 {
			x |= 16
		}
	case 6:
		x |= 64
	}
	m.set(0xad, x)
}
func (m *Machine) writeRTC(v byte) {
	i := m.SFR(0xac) & 15
	m.rtc[i] = v
	if i != 4 {
		return
	}
	if v&1 != 0 {
		binary.LittleEndian.PutUint32(m.rtc[:], uint32((m.now-m.epoch)*m.rtcHz()/Hz))
	}
	if v&2 != 0 {
		m.epoch = m.now - uint64(binary.LittleEndian.Uint32(m.rtc[:]))*Hz/m.rtcHz()
	}
	if v&0x98 != 0x98 {
		m.alarm = never
		m.alarmEnd = 0
		return
	}
	if v&2 != 0 || m.alarm == never {
		m.scheduleAlarm()
	}
}
func (m *Machine) scheduleAlarm() {
	count := uint64(binary.LittleEndian.Uint32(m.rtc[8:]))
	if count == 0 {
		count = 1 << 32
	}
	m.alarm = m.epoch + count*Hz/m.rtcHz()
	// A compare value behind the counter is reached after the next wrap.
	if int64(m.alarm-m.now) <= 0 {
		m.alarm += (1 << 32) * Hz / m.rtcHz()
	}
}
func (m *Machine) wake(flag byte) {
	m.sleep = 0
	m.set(0xb5, flag)
}
func (m *Machine) count() int { return [...]int{1, 4, 8, 16, 32, 64, 64, 64}[m.SFR(0xaa)&7] }
func (m *Machine) startSense() {
	m.set(0xb0, m.SFR(0xb0)|16)
	m.cs = m.now + uint64(1500*m.count())
}
func (m *Machine) events() {
	m.Events++
	m.clock.Ready(m.now)
	if m.now >= m.alarm {
		m.alarmEnd = m.alarm + Hz/m.rtcHz()
		if m.rtc[4]&4 != 0 {
			m.epoch = m.alarm
			m.scheduleAlarm()
		} else {
			m.alarm = never
		}
		if m.sleep != 0 && m.SFR(0xb5)&4 != 0 {
			m.wake(4)
		}
	}
	if m.now >= m.bus {
		m.bus = never
		if m.phase == 1 {
			m.phase = 2
			m.set(0xc0, 0xe1)
		} else {
			b := m.SFR(0xc2)
			ack := false
			if m.phase == 2 {
				m.phase = 3
				ack = b&1 == 0 && m.pins.Address != nil && m.pins.Address(b>>1)
			} else if m.pins.Send != nil {
				ack = m.pins.Send(b)
			}
			m.set(0xc0, 0xc1)
			if ack {
				m.set(0xc0, 0xc3)
			}
		}
	}
	if m.now >= m.adc {
		var v uint16
		if m.pins.ADC != nil {
			v = m.pins.ADC(m.SFR(0x96) & 31)
		}
		m.adc = never
		m.put(0xbd, min(v, 1023))
		m.set(0xe8, m.SFR(0xe8)&^16|32)
	}
	if m.now >= m.cs {
		m.cs = never
		var sum uint32
		mode := m.SFR(0xaa) >> 4 & 7
		ch := m.SFR(0xab)
		if mode == 5 || mode == 7 {
			ch = m.SFR(0xdd)
		}
		if m.pins.Sense != nil {
			for range m.count() {
				sum += uint32(m.pins.Sense(ch))
			}
		}
		// The comparator sees the post-accumulation average (RM 16.3).
		sum /= uint32(m.count())
		m.put(0xed, uint16(sum))
		f := m.SFR(0xb0)&^17 | 32
		if mode == 5 || mode == 7 {
			f |= 64
		}
		match := f&8 != 0 && (sum > uint32(m.word(0xfd))) != (m.SFR(0xaf)&64 != 0)
		if match {
			f |= 1
		}
		m.set(0xb0, f)
		if m.sleep == 64 && m.SFR(0xce)&1 != 0 && (match || m.SFR(0xaf)&8 != 0) {
			m.wake(0)
		}
		if mode == 6 || mode == 7 && !match {
			m.startSense()
		}
	}
}

func (m *Machine) QueueInput(b byte) { m.clock.QueueInput(b) }
func (m *Machine) Advance(now uint64) {
	if m.sleep != 0 {
		m.now = now
		if now >= m.Next() {
			m.events()
		}
		return
	}
	n := int(now - m.now)
	m.now = now
	m.clock.Advance(n)
	if after, overflow := m.clock.Timer(0x91, 0x94, 0x92, 64, &m.timer3, n); overflow && !m.bb3 && m.SFR(0xe8)&0x87 == 0x83 {
		m.startADC(m.now - uint64(after))
	}
	if m.now >= m.Next() {
		m.events()
	}
}
