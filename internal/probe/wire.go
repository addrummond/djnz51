package probe

import (
	"fmt"

	"github.com/addrummond/djnz51/internal/c2wire"
)

// Direct clocks C2 with UART TX or SPI1 hardware chip select and uses a bidirectional GPIO for C2D.
type Direct struct {
	UART, Chip string
	Line       int
	SPI        bool
}

type wire struct{ c2wire.Bus }

func newWire(p c2wire.Pins) *wire { return &wire{c2wire.Bus{Pins: p}} }

func (w *wire) connect(run operation) error {
	return stableIdentity(w, run)
}

// An interrupted session can leave a partial frame on the bus.
// Accept only consecutive matching identity reads, without resetting a
// running target or retrying the operation that follows identification.
func stableIdentity(r registers, run operation) error {
	p := newPort(r)
	var prev Identification
	for i := 0; i < 3; i++ {
		id, err := p.identity(0)
		if err != nil {
			return err
		}
		if i > 0 && id == prev {
			return run(p, id)
		}
		prev = id
	}
	return fmt.Errorf("inconsistent C2 identity reads, check target power and C2 wiring")
}

func (d Direct) connect(run operation) error {
	return d.withWire(func(w *wire) error { return w.connect(run) })
}

// ResetTarget can recover an incomplete frame or a latched breakpoint.
// Claim the transport first, but require a stable identity only after the
// physical pulse. Never retry a reset on a failed identity check.
func (d Device) ResetTarget() (Identification, error) {
	var result Identification
	var err error
	switch {
	case d.Direct != nil:
		err = d.Direct.withWire(func(w *wire) error {
			var e error
			result, e = resetTarget(w, w.Reset)
			return e
		})
	case d.Pico:
		p, e := d.openPico()
		if e != nil {
			return result, e
		}
		defer p.Close()
		return resetTarget(p, p.reset)
	default:
		return result, fmt.Errorf("physical C2 reset requires a Pi or Pico transport")
	}
	return result, err
}

func resetTarget(r registers, pulse func() error) (Identification, error) {
	var result Identification
	if err := pulse(); err != nil {
		return result, fmt.Errorf("C2CK reset: %w", err)
	}
	err := stableIdentity(r, func(_ c2Port, id Identification) error {
		result = id
		return nil
	})
	if err != nil {
		return result, fmt.Errorf("C2CK reset sent, identification failed: %w", err)
	}
	return result, nil
}
