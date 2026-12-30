package picoprobe

import (
	"errors"
	"fmt"

	"github.com/addrummond/djnz51/internal/c2wire"
)

type Engine interface {
	Frame(byte, byte) (byte, error)
	Pulse() error
	Reset() error
}

type Bus struct {
	Engine
	Interrupted                                bool
	Frames, Failures, Realignments, Recoveries uint32
}

func (b *Bus) Frame(op, v byte) (byte, error) {
	if b.Interrupted {
		return 0, errors.New("C2 interrupted, reset required")
	}
	b.Frames++
	result, err := b.Engine.Frame(op, v)
	if err != nil {
		b.Failures++
		b.Interrupted = true
	}
	return result, err
}
func (b *Bus) Address(v byte) error    { _, e := b.Frame(3, v); return e }
func (b *Bus) WriteData(v byte) error  { _, e := b.Frame(1, v); return e }
func (b *Bus) ReadData() (byte, error) { return b.Frame(0, 0) }
func (b *Bus) Status() (byte, error)   { return b.Frame(2, 0) }

// Only the c2stress bench build implements Tune.
func (s *Server) disturb(port c2wire.Port, offset byte) error {
	if _, bench := s.Bus.Engine.(interface{ Tune(byte, byte) error }); bench {
		if offset == 0 && s.session.active {
			return s.Bus.Reset()
		}
		if offset > 0 && offset < 12 && !s.session.active {
			for range offset {
				if err := s.Bus.Pulse(); err != nil {
					return err
				}
			}
			if err := realign(port, s.Bus.Pulse); err != nil {
				return err
			}
			s.Bus.Realignments++
			return nil
		}
	}
	return errors.New("fault injection requires dedicated stress probe")
}

// Check identity without resetting or retrying after a mismatch.
func checkIdentity(port c2wire.Port, n uint16, revision byte) error {
	if n == 0 || n > 512 {
		return errors.New("invalid sample count")
	}
	for i := range n {
		for reg, want := range [2]byte{0x25, revision} {
			v, e := port.ReadRegister(byte(reg))
			if e != nil {
				return e
			}
			if v != want {
				return fmt.Errorf("identity %d register %d: got %#x, expected %#x", i, reg, v, want)
			}
		}
	}
	return nil
}
