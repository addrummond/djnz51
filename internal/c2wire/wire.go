// Package c2wire implements C2 framing on Linux and the Pico.
package c2wire

import (
	"errors"
	"fmt"
	"time"
)

type Pins interface {
	Reset() error
	Pulse() error
	Drive(bool) error
	Release() error
	Sample() (bool, error)
}

type Bus struct {
	Pins
	Interrupted bool
}

// Both waits allow for Linux scheduling delays. Track the longest gap
// between observations so a stalled host can be distinguished from a
// continuously polled device that never became ready.
const wireTimeout = 250 * time.Millisecond

func Poll(name, hint string, poll func() (bool, error)) error {
	start := time.Now()
	last := start
	var gap time.Duration
	for {
		ready, err := poll()
		if err != nil || ready {
			return err
		}
		now := time.Now()
		gap = max(gap, now.Sub(last))
		last = now
		if elapsed := now.Sub(start); elapsed >= wireTimeout {
			if gap >= wireTimeout/2 {
				hint = "long polling gap, check host load or process suspension"
			}
			return fmt.Errorf("%s timed out after %s (longest poll %s): %s", name, elapsed.Round(time.Millisecond), gap.Round(time.Microsecond), hint)
		}
	}
}

// AN127 section 1.5. INS, LENGTH and bytes travel least significant bit
// first. START and STOP are clocked with the host's data driver disabled.
func (w *Bus) sendBits(bits byte, n int) error {
	for i := 0; i < n; i++ {
		if err := w.Drive(bits&1 != 0); err != nil {
			return err
		}
		if err := w.Pulse(); err != nil {
			return err
		}
		bits >>= 1
	}
	return nil
}

func (w *Bus) readBit() (bool, error) {
	if err := w.Pulse(); err != nil {
		return false, err
	}
	return w.Sample()
}

func (w *Bus) Frame(ins, value byte) (result byte, err error) {
	if w.Interrupted {
		return 0, errors.New("C2 frame interrupted, refusing further clocks until reset")
	}
	defer func() {
		if err != nil {
			w.Interrupted = true
			err = errors.Join(err, w.Release())
		}
	}()
	if err = w.Pulse(); err != nil {
		return 0, err
	}
	data := ins&2 == 0
	write := ins&1 != 0
	if err = w.sendBits(ins, 2); err != nil {
		return 0, err
	}
	if data {
		if err = w.sendBits(0, 2); err != nil {
			return 0, err
		}
	}
	if write {
		if err = w.sendBits(value, 8); err != nil {
			return 0, err
		}
	}
	if err = w.Release(); err != nil {
		return 0, err
	}
	if data {
		if err = Poll("C2 WAIT", "check target power, C2CK and C2D wiring", w.readBit); err != nil {
			return 0, err
		}
	}
	if !write {
		for i := 0; i < 8; i++ {
			bit, e := w.readBit()
			if e != nil {
				return 0, e
			}
			if bit {
				result |= 1 << i
			}
		}
	}
	return result, w.Pulse()
}
