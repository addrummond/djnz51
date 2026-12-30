package picoprobe

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/addrummond/djnz51/internal/c2wire"
)

// Capture reads idle C2D independently of the C2 bus controller.
type Capture interface {
	Start()
	Read() (byte, bool, error)
	Stop()
}

type Server struct {
	Capture   Capture
	capturing bool
	Bus       Bus
	stream    stream
	session   session
	expired   bool
	cleanup   error
	UART      interface {
		Exchange(baud uint32, discard bool, tx, rx []byte) (int, error)
	}
}

func (s *Server) Handle(req, res *Packet) {
	*res = Packet{Seq: req.Seq}
	if err := s.execute(req.Code, req.Data[:req.N], res); err != nil {
		res.Code = Failed
		if s.Bus.Interrupted {
			res.Code = Interrupted
		}
		res.N = copy(res.Data[:], err.Error())
	}
}

func (s *Server) execute(op byte, d []byte, r *Packet) error {
	port := c2wire.Port{Registers: &s.Bus}
	ctx := context.Background()
	if s.session.active && (time.Now().After(s.session.expires) || op == Hello && len(d) == 0) {
		s.expire()
	}
	if op == Hello && len(d) == 0 {
		s.stopCapture()
		s.stream.active = false
		s.expired = false
		if s.cleanup != nil {
			e := s.cleanup
			s.cleanup = nil
			return fmt.Errorf("abandoned session: %w", e)
		}
	} else if s.expired {
		return errors.New("Pico session expired, reconnect")
	}
	if op == Disturb && len(d) == 1 && !s.stream.active {
		return s.disturb(port, d[0])
	}
	if s.session.active {
		s.session.expires = time.Now().Add(Lease)
		if op == KeepAlive {
			return s.debug(port, op, d, r)
		}
		if op != Frame && op != Start && op != Drain && op != Stop && op != Stats {
			if s.stream.active {
				return errors.New("stop Pico stdout first")
			}
			return s.debug(port, op, d, r)
		}
		if op == Frame && len(d) == 2 && d[0] == 1 {
			return errors.New("raw write during debug")
		}
	}
	if s.stream.active && op != Drain && op != Stop {
		return errors.New("stop Pico stdout first")
	}
	switch op {
	case CaptureC2D, BootC2D:
		if len(d) == 0 && s.Capture != nil && !s.Bus.Interrupted {
			// Start immediately after reset release so the first sync
			// pulse cannot arrive during a USB round trip.
			if op == BootC2D {
				if err := port.RestartFPCTL(); err != nil {
					return err
				}
			}
			s.stream.start(0, 0, 0)
			s.Capture.Start()
			s.capturing = true
			return nil
		}
	case Begin, Boot:
		if len(d) == 0 {
			err := s.session.begin(port, op == Boot)
			if err != nil && s.session.active {
				s.session.active = false
				return errors.Join(err, s.session.finish(port))
			}
			return err
		}
	case Hello:
		if len(d) == 0 {
			r.N = copy(r.Data[:], Version)
			return nil
		}
	case Stats:
		if len(d) == 0 {
			for i, v := range []uint32{s.Bus.Frames, s.Bus.Failures, s.Bus.Realignments, s.Bus.Recoveries} {
				binary.LittleEndian.PutUint32(r.Data[4*i:], v)
			}
			r.N = 16
			return nil
		}
	case Tune:
		if engine, ok := s.Bus.Engine.(interface{ Tune(byte, byte) error }); ok && len(d) == 2 {
			return engine.Tune(d[0], d[1])
		}
	case Check:
		if len(d) == 3 {
			return checkIdentity(port, binary.LittleEndian.Uint16(d), d[2])
		}
	case Frame:
		if len(d) == 2 && d[0] <= 3 {
			v, err := s.Bus.Frame(d[0], d[1])
			r.Data[0], r.N = v, 1
			return err
		}
	case Reset:
		if len(d) == 0 {
			if err := s.Bus.Reset(); err != nil {
				return err
			}
			s.Bus.Interrupted = false
			return nil
		}
	case Send:
		if len(d) > 0 {
			for _, v := range d {
				if err := port.Send(ctx, v); err != nil {
					return err
				}
			}
			return nil
		}
	case Receive:
		if len(d) == 1 && d[0] > 0 && d[0] <= Max {
			r.N = int(d[0])
			for i := range r.N {
				v, err := port.Receive(ctx)
				if err != nil {
					return err
				}
				r.Data[i] = v
			}
			return nil
		}
	case Start:
		if s.session.active && len(d) == 4 && d[2] >= 128 && d[3] > 0 && int(d[2])+int(d[3]) <= 255 {
			s.stream.start(binary.LittleEndian.Uint16(d), int(d[2]), int(d[3]))
			return nil
		}
	case Drain, Stop:
		if len(d) == 0 && s.stream.active {
			if op == Stop {
				s.stopCapture()
			}
			return s.stream.read(op == Stop, r)
		}
	case UART:
		if len(d) >= UARTHeader && (d[4] == 0 || d[4] == 1 && len(d) == UARTHeader) {
			baud := binary.LittleEndian.Uint32(d)
			if baud >= 1200 && baud <= 115200 {
				var err error
				r.N, err = s.UART.Exchange(baud, d[4] != 0, d[UARTHeader:], r.Data[:])
				return err
			}
		}
	}
	return errors.New("invalid Pico command")
}

// The main loop owns both the bus and the FIFO. A pending USB request
// can only take control between complete C2 transactions.
type stream struct {
	active, ending, hit, realigned bool
	trap                           uint16
	addr, capacity                 int
	expires                        time.Time
	stopped                        bool
	err                            error
	buf                            [8192]byte
	head, used                     int
}

func (s *stream) start(trap uint16, addr, capacity int) {
	s.active = true
	s.ending, s.hit, s.realigned, s.stopped = false, false, false, false
	s.trap, s.addr, s.capacity = trap, addr, capacity
	s.head, s.used, s.err = 0, 0, nil
	s.expires = time.Now().Add(2 * time.Second)
}

// Stop sampling before the final drain. Deliver queued bytes before any
// user breakpoint or target error, even if the host cancelled concurrently.
func (s *stream) read(stop bool, r *Packet) error {
	s.expires = time.Now().Add(2 * time.Second)
	s.ending = s.ending || stop
	if s.used > 0 {
		r.N = min(len(r.Data), s.used)
		n := copy(r.Data[:r.N], s.buf[s.head:])
		copy(r.Data[n:r.N], s.buf[:r.N-n])
		s.head = (s.head + r.N) % len(s.buf)
		s.used -= r.N
		return nil
	}
	if stop {
		s.active = false
	}
	if s.stopped {
		r.Code = Stopped
	}
	return s.err
}

func (s *Server) stopCapture() {
	if s.capturing {
		s.Capture.Stop()
		s.capturing = false
	}
}

// Poll runs independently of USB reads. Reserve a complete mailbox
// before sampling so a full FIFO applies backpressure at the next trap.
func (s *Server) Poll() bool {
	if s.session.active && time.Now().After(s.session.expires) {
		s.expire()
		return false
	}
	st := &s.stream
	if !st.active || st.ending || st.stopped || st.err != nil {
		return false
	}
	if time.Now().After(st.expires) {
		s.stopCapture()
		st.err = errors.New("Pico stdout host timeout")
		return false
	}
	if s.capturing {
		b, ok, err := s.Capture.Read()
		if ok && st.used == len(st.buf) {
			err = errors.New("C2D output queue full")
		}
		if err != nil {
			s.stopCapture()
			st.err = err
			return false
		}
		if ok {
			st.enqueue([]byte{b})
		}
		return ok
	}
	if len(st.buf)-st.used < st.capacity {
		return false
	}
	st.err = st.poll(c2wire.Port{Registers: &s.Bus}, s.Bus.Pulse)
	if st.realigned && st.err == nil {
		s.Bus.Realignments++
	}
	return true
}

func (s *stream) poll(p c2wire.Port, pulse func() error) error {
	time.Sleep(100 * time.Microsecond)
	status, err := p.Status()
	if err != nil {
		return err
	}
	if status == 0xff {
		s.hit = false
		if s.realigned {
			return errInvalidStatus
		}
		s.realigned = true
		return realign(p, pulse)
	}
	s.realigned = false
	// Require two consecutive indications before latching the halt.
	previous := s.hit
	s.hit = status&c2wire.BreakStop != 0
	if !s.hit || !previous {
		return nil
	}
	s.hit = false
	if err := p.SetControl(1); err != nil {
		return err
	}
	ctx := context.Background()
	pc, err := p.ReadPC(ctx)
	if err != nil {
		return err
	}
	if pc != s.trap {
		s.stopped = true
		return nil
	}
	var buf [128]byte
	data, err := p.Mailbox(ctx, s.addr, s.capacity, &buf)
	if err != nil {
		return err
	}
	if err := p.SetControl(0); err != nil {
		return err
	}
	s.enqueue(data)
	return nil
}

func (s *stream) enqueue(data []byte) {
	tail := (s.head + s.used) % len(s.buf)
	n := copy(s.buf[tail:], data)
	copy(s.buf[:], data[n:])
	s.used += len(data)
}

var errInvalidStatus = errors.New("invalid C2 status during breakpoint poll")

// An SB1 can lose framing during live polling. Repeating a 12-clock
// status frame need not change the offset. Shift by one released clock
// per attempt, only between complete status reads. Never repeat a data
// write or issue a reset. Require a stable SB1 ID before returning.
func realign(p c2wire.Port, pulse func() error) error {
	for range 12 {
		if err := pulse(); err != nil {
			return err
		}
		v, err := p.Status()
		if err != nil {
			return err
		}
		if v != 0 && v != c2wire.BreakStop {
			continue
		}
		again, err := p.Status()
		if err != nil {
			return err
		}
		if v != again {
			continue
		}
		for range 2 {
			id, err := p.ReadRegister(0)
			if err != nil {
				return err
			}
			if id != 0x25 {
				return errInvalidStatus
			}
		}
		return nil
	}
	return errInvalidStatus
}
