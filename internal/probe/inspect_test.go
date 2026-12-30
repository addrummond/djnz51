package probe

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// Model the SB1 debug monitor. Stop at the last enabled comparator so
// the fourth slot, address byte order and enable mask are observable.
type monitor struct {
	addr, ctl, page    byte
	direct, debug, ram [256]byte
	xram               [4096]byte
	req, reply         []byte
	hit                bool
	timeout            bool
	cancel             func()
	fail               byte
}

func (m *monitor) connect(run operation) error {
	return run(newPort(m), Identification{DeviceID: 0x25})
}
func (m *monitor) Address(a byte) error { m.addr = a; return nil }
func (m *monitor) Status() (byte, error) {
	if m.hit {
		return 4, nil
	}
	if len(m.reply) > 0 {
		return 1, nil
	}
	return 0, nil
}
func (m *monitor) ReadData() (byte, error) {
	if m.addr == 2 {
		return m.ctl, nil
	}
	if len(m.reply) == 0 {
		return 0, errors.New("empty reply")
	}
	b := m.reply[0]
	m.reply = m.reply[1:]
	return b, nil
}
func (m *monitor) get(a byte) byte {
	if a == 0xa7 {
		return m.page
	}
	if m.page == 1 && a >= 0x80 {
		if a == 0x84 {
			at := int(m.debug[0xad]) | int(m.debug[0xc7])<<8
			v := m.xram[at]
			m.debug[0xad], m.debug[0xc7] = byte(at+1), byte((at+1)>>8)
			return v
		}
		return m.debug[a]
	}
	return m.direct[a]
}
func (m *monitor) WriteData(v byte) error {
	if m.addr == 2 {
		m.ctl = v
		m.hit = false
		if v == 0 && m.debug[0xf4]&15 != 0 {
			if m.cancel != nil {
				m.cancel()
			}
			if !m.timeout {
				for i, a := range []byte{0x85, 0xab, 0xce, 0xd2} {
					if m.debug[0xf4]&(1<<i) != 0 {
						m.hit = true
						m.direct[32] = m.debug[a]
						m.direct[33] = m.debug[a+1]
					}
				}
			}
		}
		return nil
	}
	if m.addr != 0xb4 || m.ctl != 1 {
		return errors.New("command outside halt")
	}
	m.req = append(m.req, v)
	if len(m.req) == 1 {
		m.reply = append(m.reply, 13)
		switch v {
		case 1:
			m.reply = append(m.reply, 9)
			m.req = nil
		case 0:
			m.direct[32]++
			m.req = nil
		case 9, 10, 11:
		default:
			return fmt.Errorf("unexpected command %x", v)
		}
		return nil
	}
	if len(m.req) < 3 {
		return nil
	}
	cmd, a, n := m.req[0], m.req[1], m.req[2]
	if cmd == 10 {
		if len(m.req) < 4 {
			return nil
		}
		m.req = nil
		if a == m.fail {
			m.fail = 0
			return errors.New("write failed")
		}
		if a == 0xa7 {
			m.page = v
			return nil
		}
		if m.page != 1 || a == 0x84 {
			return fmt.Errorf("unexpected write to %x on page %x", a, m.page)
		}
		m.debug[a] = v
		return nil
	}
	for range n {
		if cmd == 11 {
			m.reply = append(m.reply, m.ram[a])
		} else {
			m.reply = append(m.reply, m.get(a))
		}
		a++
	}
	m.req = nil
	return nil
}

func TestDebugSnapshot(t *testing.T) {
	m := &monitor{page: 15}
	m.direct[0xe3] = 3
	copy(m.direct[0x22:], []byte{42, 1, 2, 3, 4, 0x34, 0x12})
	m.direct[0x81] = 0x85
	m.direct[0xf0] = 0xee
	m.ram[3] = 5
	m.ram[0xff] = 99
	m.debug[0xad] = 11
	m.debug[0xc7] = 12
	m.xram[254] = 3
	m.xram[255] = 9
	before := m.debug
	o := DebugOptions{Registers: true, IRAM: MemoryRange{0, 256}, XRAM: MemoryRange{254, 2}}
	r, err := debugTarget(t.Context(), m.connect, o)
	want := CPURegisters{A: 42, B: 0xee, SP: 0x85, PSW: 1, DPTR: 0x1234, R: [8]byte{2, 3, 4, 5}}
	if err != nil || r.Registers == nil || *r.Registers != want || len(r.IRAM) != 256 || !slices.Equal(r.IRAM[:8], want.R[:]) || r.IRAM[255] != 99 || !slices.Equal(r.XRAM, []byte{3, 9}) || m.debug != before || m.page != 15 || m.ctl != 0 {
		t.Fatal(r, err)
	}
	m.direct[0x23] = 0x18
	m.ram[24] = 0xaa
	r, err = debugTarget(t.Context(), m.connect, DebugOptions{Registers: true})
	if err != nil || r.Registers.R[0] != 0xaa {
		t.Fatal(r, err)
	}
}

func TestHardwareBreakpoints(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"hit", ""}, {"occupied", "already active"}, {"timeout", "no hardware breakpoint"}, {"interrupt", "canceled"}, {"partial", "write failed"}, {"small", "outside"}, {"no XRAM", "no XRAM"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			m := &monitor{page: 15}
			m.direct[0xe3] = 3
			m.debug[0xf4] = 0x80
			m.debug[0x85] = 0xbb
			m.debug[0xd3] = 0x11
			o := DebugOptions{Breakpoints: []uint16{1, 2, 3, 0x1234}, Timeout: time.Second, Steps: 1}
			switch tc.name {
			case "occupied":
				m.timeout = true
				m.debug[0xf4] = 1
			case "timeout":
				m.timeout = true
				o.Timeout = time.Nanosecond
			case "interrupt":
				m.timeout = true
				m.cancel = cancel
			case "partial":
				m.fail = 0xac
			case "small":
				m.direct[0xe3] = 6
			case "no XRAM":
				m.direct[0xe3] = 9
				o.XRAM.Count = 1
			}
			before := m.debug
			result, err := debugTarget(ctx, m.connect, o)
			if tc.want == "" {
				if err != nil || !slices.Equal(result.PCs, []uint16{0x1234, 0x1235}) {
					t.Fatal(result, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatal(err)
			}
			if m.debug != before || m.page != 15 || m.ctl != 0 || m.hit {
				t.Fatalf("state not restored: page %d ctl %d hit %t", m.page, m.ctl, m.hit)
			}
		})
	}
}

func TestDebugSession(t *testing.T) {
	m := &monitor{}
	m.direct[0xe3] = 3
	m.direct[32] = 0x10
	ctx := t.Context()
	err := withDebugSession(ctx, m.connect, func(s *DebugSession) error {
		for _, pc := range []uint16{0x10, 0x11} {
			for range 2 {
				r, e := s.Execute(ctx, DebugOptions{})
				if e != nil || !slices.Equal(r.PCs, []uint16{pc}) || m.ctl != 1 {
					t.Fatalf("stop at %x, got %v ctl %d err %v", pc, r, m.ctl, e)
				}
			}
			// A step from 0x10 hits 0x11 before the third comparator is armed.
			hit, e := s.Continue(ctx, []uint16{0x10, 0x11, 0x12}, time.Second)
			if e != nil || !hit || m.ctl != 1 || m.debug[0xf4] != 0 {
				t.Fatal(hit, e, m.ctl)
			}
		}
		hit, e := s.Continue(ctx, nil, time.Nanosecond)
		if e != nil || hit || m.ctl != 1 {
			t.Fatal(hit, e, m.ctl)
		}
		return context.Canceled
	})
	if !errors.Is(err, context.Canceled) || m.ctl != 0 {
		t.Fatal(err, m.ctl)
	}
}

func TestBB3DebugSession(t *testing.T) {
	m := &monitor{page: 0x30}
	m.direct[0xad] = 1
	m.debug[xLow], m.debug[xHigh] = 7, 3
	m.xram[0xfff] = 0x5a
	before := m.debug
	connect := func(run operation) error { return run(newPort(m), Identification{DeviceID: 0x34}) }
	opts := DebugOptions{Breakpoints: []uint16{0xf9f0}, Timeout: time.Second, XRAM: MemoryRange{0xfff, 1}}
	r, err := debugTarget(t.Context(), connect, opts)
	if err != nil || !slices.Equal(r.PCs, []uint16{0xf9f0}) || !slices.Equal(r.XRAM, []byte{0x5a}) || m.ctl != 0 || m.page != 0x30 || m.debug != before {
		t.Fatal(r, err, m.page, m.ctl)
	}
	m.direct[0xad] = 0x41
	if _, err = debugTarget(t.Context(), connect, opts); err == nil || m.ctl != 0 || m.page != 0x30 || m.debug != before {
		t.Fatal("LB1", err)
	}
	m.direct[0xe3] = 3
	for _, o := range []DebugOptions{{XRAM: MemoryRange{255, 2}}, {Breakpoints: opts.Breakpoints, Timeout: time.Second}} {
		if _, err = debugTarget(t.Context(), m.connect, o); err == nil || m.ctl != 0 || m.page != 0x30 || m.debug != before {
			t.Fatal("SB1", err)
		}
	}
}
