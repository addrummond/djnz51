package picoprobe

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/addrummond/djnz51/internal/c2wire"
)

// Host commands are complete monitor transactions. A lost host cannot
// strand half a step, SFR write or mailbox transfer in the USB queue.
const Lease = 3 * time.Second
const (
	page   = 0xa7
	enable = 0xf4
)

// Comparator enable first, then low/high pairs and the XRAM cursor.
var guarded = [...]byte{enable, 0x85, 0x86, 0xab, 0xac, 0xce, 0xcf, 0xd2, 0xd3, 0xad, 0xc7}

type session struct {
	active      bool
	expires     time.Time
	revision    byte
	oldPage     byte
	pageChanged bool
	saved       [len(guarded)]byte
	dirty       uint16
}

func sb1(p c2wire.Port) (byte, error) {
	id, err := p.ReadRegister(0)
	if err != nil {
		return 0, err
	}
	if id != 0x25 {
		return 0, fmt.Errorf("expected SB1, got %#x", id)
	}
	return p.ReadRegister(1)
}

func halt(p c2wire.Port) error {
	if err := p.SetControl(1); err != nil {
		return err
	}
	return haltCommand(p)
}

func haltCommand(p c2wire.Port) error {
	ctx := context.Background()
	if err := p.Command(ctx, 1); err != nil {
		return err
	}
	_, err := p.Receive(ctx)
	return err
}

func (s *session) begin(p c2wire.Port, boot bool) error {
	rev, err := sb1(p)
	if err != nil {
		return err
	}
	if !boot {
		status, e := p.Status()
		if e != nil {
			return e
		}
		if status&c2wire.BreakStop != 0 {
			return errors.New("already stopped")
		}
		ctl, e := p.ReadRegister(c2wire.FPCTL)
		if e != nil {
			return e
		}
		if ctl != 0 {
			return errors.New("target not running")
		}
	}
	*s = session{active: true, revision: rev, expires: time.Now().Add(Lease)}
	if !boot {
		return halt(p)
	}
	if err = p.Address(c2wire.FPCTL); err != nil {
		return err
	}
	if err = p.WriteData(2); err != nil {
		return err
	}
	time.Sleep(50 * time.Millisecond)
	if err = p.WriteData(1); err != nil {
		return err
	}
	if err = haltCommand(p); err != nil {
		return err
	}
	pc, err := p.ReadPC(context.Background())
	if err == nil && pc != 0 {
		return fmt.Errorf("expected reset vector, stopped at %#x", pc)
	}
	return err
}

func get(p c2wire.Port, a byte) (byte, error) {
	var b [1]byte
	err := p.ReadDebug(context.Background(), c2wire.DirectRead, a, b[:])
	return b[0], err
}
func put(p c2wire.Port, a, v byte) error {
	ctx := context.Background()
	if err := p.Direct(ctx, 0x0a, a, 1); err != nil {
		return err
	}
	if err := p.Send(ctx, v); err != nil {
		return err
	}
	got, err := get(p, a)
	if err == nil && got != v {
		return fmt.Errorf("SFR %#x read %#x, expected %#x", a, got, v)
	}
	return err
}

// Remember original values before each first mutation, including partial
// breakpoint setup and the page and address cursor used by RAM inspection.
func (s *session) write(p c2wire.Port, a, v byte) error {
	if a == page {
		if !s.pageChanged {
			old, err := get(p, page)
			if err != nil {
				return err
			}
			s.oldPage = old
			s.pageChanged = true
		}
		if err := put(p, a, v); err != nil {
			return err
		}
		s.pageChanged = v != s.oldPage
		return nil
	}
	for i, reg := range guarded {
		if a != reg {
			continue
		}
		current, err := get(p, page)
		if err != nil {
			return err
		}
		if current != 1 {
			return errors.New("expected debug page")
		}
		mask := uint16(1) << i
		if s.dirty&mask == 0 {
			old, e := get(p, a)
			if e != nil {
				return e
			}
			s.saved[i] = old
			s.dirty |= mask
		}
		if err = put(p, a, v); err != nil {
			return err
		}
		// Reading the XRAM data port advances the cursor even when its
		// initial value matched the requested address.
		if i < 9 && s.saved[i] == v {
			s.dirty &^= mask
		}
		return nil
	}
	return errors.New("unsupported debug register")
}

// Only recover a debugger-owned SB1. Never reset the MCU, replay a flash
// operation or resume with partially restored comparators.
func (s *session) finish(p c2wire.Port) error {
	rev, err := sb1(p)
	if err != nil {
		return err
	}
	if rev != s.revision {
		return errors.New("SB1 revision changed")
	}
	status, err := p.Status()
	if err != nil {
		return err
	}
	if status == 0xff {
		return errInvalidStatus
	}
	ctl, err := p.ReadRegister(c2wire.FPCTL)
	if err != nil {
		return err
	}
	switch {
	case status&c2wire.BreakStop != 0:
		if err = p.SetControl(1); err != nil {
			return err
		}
	case ctl == 0:
		if s.dirty == 0 && !s.pageChanged {
			return nil
		}
		if err = halt(p); err != nil {
			return err
		}
	case ctl != 1:
		return fmt.Errorf("unexpected control %#x during detach", ctl)
	}
	if s.dirty != 0 {
		if !s.pageChanged {
			s.oldPage, err = get(p, page)
			if err != nil {
				return err
			}
			s.pageChanged = true
		}
		if err = put(p, page, 1); err != nil {
			return err
		}
		for i, a := range guarded {
			if s.dirty&(1<<i) != 0 {
				if err = put(p, a, s.saved[i]); err != nil {
					return err
				}
			}
		}
	}
	if s.pageChanged {
		if err = put(p, page, s.oldPage); err != nil {
			return err
		}
	}
	return p.SetControl(0)
}

func (s *Server) expire() {
	s.stream.active = false
	s.session.active = false
	s.expired = true
	s.cleanup = s.session.finish(c2wire.Port{Registers: &s.Bus})
	if s.cleanup == nil {
		s.Bus.Recoveries++
	}
}

func (s *Server) debug(p c2wire.Port, op byte, d []byte, r *Packet) error {
	if !s.session.active {
		return errors.New("no Pico debug session")
	}
	switch op {
	case End:
		if len(d) == 0 {
			if err := s.session.finish(p); err != nil {
				return err
			}
			s.session.active = false
			return nil
		}
	case KeepAlive:
		if len(d) == 0 {
			return nil
		}
	case Control:
		if len(d) == 1 && d[0] <= 1 {
			return p.SetControl(d[0])
		}
	case Halt:
		if len(d) == 0 {
			return halt(p)
		}
	case DebugStep:
		if len(d) == 0 {
			return p.Command(context.Background(), 0)
		}
	case DebugRead:
		if len(d) == 3 && (d[0] == c2wire.DirectRead || d[0] == c2wire.IndirectRead) && d[2] > 0 && d[2] <= Max {
			r.N = int(d[2])
			return p.ReadDebug(context.Background(), d[0], d[1], r.Data[:r.N])
		}
	case DebugWrite:
		if len(d) == 2 {
			return s.session.write(p, d[0], d[1])
		}
	}
	return errors.New("invalid debug request")
}
