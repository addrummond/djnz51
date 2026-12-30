package probe

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/addrummond/djnz51/internal/target"
)

func TestSemihostStream(t *testing.T) {
	dev, _ := target.Parse("efm8sb1")
	image := &Image{profile: dev, host: &target.Semihosting{Breakpoint: 0x456, Length: 0x80, Capacity: 127}}
	for _, n := range []int{0, 1, 2, 32, 127, 128} {
		ctx, cancel := context.WithCancel(t.Context())
		m := &monitor{page: 15, cancel: cancel}
		m.direct[0xe3] = 3
		m.debug[breakEnable] = 0x80
		m.debug[breakAddress[0]] = 17
		saved := m.debug
		m.ram[128] = byte(n)
		for j := range 127 {
			m.ram[129+j] = byte(j)
		}
		var out bytes.Buffer
		err := withDebugSession(ctx, m.connect, func(s *DebugSession) error {
			return s.Stream(ctx, image, &out, 0)
		})
		cancel()
		if n == 0 || n > 127 {
			if err == nil || out.Len() != 0 {
				t.Fatal("accepted invalid length", n)
			}
		} else if err != nil || !bytes.Equal(out.Bytes(), m.ram[129:129+n]) {
			t.Fatalf("%d: %x %v", n, out.Bytes(), err)
		}
		if m.ctl != 0 || m.debug != saved || m.page != 15 || len(m.reply) != 0 {
			t.Fatal("incomplete cleanup", n)
		}
	}
}

// Hit the trap once, then a user breakpoint, without disarming between stops.
type hostMonitor struct {
	monitor
	resumes int
}

func (m *hostMonitor) WriteData(v byte) error {
	if err := m.monitor.WriteData(v); err != nil {
		return err
	}
	if m.addr == fpctl && v == 0 && m.hit {
		m.resumes++
		if m.resumes == 2 {
			m.direct[32] = m.debug[0x85]
			m.direct[33] = m.debug[0x86]
		}
	}
	return nil
}

func TestSemihostContinue(t *testing.T) {
	m := new(hostMonitor)
	m.direct[0xe3] = 3
	m.ctl = 1
	copy(m.ram[128:], []byte{2, 'a', '\n'})
	var out bytes.Buffer
	s := DebugSession{cpu: debugCPU{newPort(m), context.Background()}, host: &hostConsole{0x456, 128, 32, &out}}
	if s.CheckBreakpoints([]uint16{0x456}) == nil || s.CheckBreakpoints([]uint16{1, 2, 3, 4}) == nil || s.CheckBreakpoints([]uint16{1, 2, 3}) != nil {
		t.Fatal("invalid breakpoint reservation")
	}
	hit, err := s.Continue(t.Context(), []uint16{0x123}, time.Second)
	if err != nil || !hit || out.String() != "a\n" || m.resumes != 2 || m.debug[breakEnable] != 0 || m.ctl != 1 {
		t.Fatal(err, hit, out.String(), m.resumes)
	}
	out.Reset()
	m.direct[32], m.direct[33] = 0x55, 0x04
	if _, err = s.Execute(t.Context(), DebugOptions{Steps: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Execute(t.Context(), DebugOptions{}); err != nil || out.String() != "a\n" {
		t.Fatal(err, out.String())
	}
	s.host.out = shortOutput{}
	if err = s.runToBreak(t.Context(), DebugOptions{Timeout: time.Second}); !errors.Is(err, io.ErrShortWrite) || m.debug[breakEnable] != 0 {
		t.Fatal(err)
	}
}

type shortOutput struct{}

func (shortOutput) Write([]byte) (int, error) { return 0, nil }

func TestSemihostResetHalted(t *testing.T) {
	m := new(monitor)
	cpu := debugCPU{newPort(m), t.Context()}
	if err := cpu.resetHalted(); err != nil || m.ctl != halted || len(m.reply) != 0 {
		t.Fatal(err)
	}
	m.direct[32] = 3
	if err := cpu.resetHalted(); err == nil {
		t.Fatal("accepted late halt")
	}
}

func TestStreamHaltTransactions(t *testing.T) {
	b := &debugBus{}
	err := attachSession(t.Context(), b.connect, debugCPU.haltStream, func(s *DebugSession) error {
		s.host = &hostConsole{}
		if err := s.cpu.SetControl(0); err != nil {
			return err
		}
		return s.stopRunning()
	})
	want := [][2]byte{{fpctl, 1}, {fpctl, 0}, {fpctl, 1}, {fpctl, 0}}
	if err != nil || !slices.Equal(b.writes, want) {
		t.Fatalf("attach and cleanup %x: %v", b.writes, err)
	}
	b = &debugBus{replies: []byte{13, 0, 0}}
	cpu := debugCPU{newPort(b), t.Context()}
	if err := cpu.resetHalted(); err != nil {
		t.Fatal(err)
	}
	want = [][2]byte{{fpctl, 2}, {fpctl, 1}, {fpdat, directRead}, {fpdat, 0x20}, {fpdat, 2}}
	if !slices.Equal(b.writes, want) {
		t.Fatalf("reset %x", b.writes)
	}
}

func TestBB3Semihost(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m := &monitor{page: 0x10, cancel: cancel}
	m.direct[0xad] = 1
	copy(m.ram[128:], []byte{2, 'b', '\n'})
	connect := func(run operation) error { return run(newPort(m), Identification{DeviceID: 0x34}) }
	dev, _ := target.Parse("efm8bb3")
	sb1, _ := target.Parse("efm8sb1")
	h := &target.Semihosting{Breakpoint: 0x8500, Length: 128, Capacity: 32}
	var out bytes.Buffer
	err := withDebugSession(ctx, connect, func(s *DebugSession) error {
		if s.EnableSemihosting(&Image{profile: sb1, host: h}, &out) == nil {
			return errors.New("accepted SB1 image")
		}
		return s.Stream(ctx, &Image{profile: dev, host: h}, &out, time.Second)
	})
	if err != nil || out.String() != "b\n" || m.ctl != 0 || m.page != 0x10 || m.debug[breakEnable] != 0 {
		t.Fatal(err, out.String(), m.page, m.ctl)
	}
}
