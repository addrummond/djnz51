package probe

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/addrummond/djnz51/internal/c2wire"
	"github.com/addrummond/djnz51/internal/ihex"
)

const (
	fpctl     = c2wire.FPCTL
	fpdat     = c2wire.FPDAT
	blockRead = 0x06
	inBusy    = c2wire.InBusy
	outReady  = c2wire.OutReady
)

func (p c2Port) restart() error {
	// FPCTL itself needs a complete frame. Recover an interrupted
	// transaction with a physical reset, even if restart itself failed.
	physicalReset := func() func() error {
		switch r := p.Registers.(type) {
		case *wire:
			if r.Interrupted {
				return r.Reset
			}
		case *picoLink:
			if r.interrupted {
				return r.reset
			}
		}
		return nil
	}
	if reset := physicalReset(); reset != nil {
		return reset()
	}
	err := p.RestartFPCTL()
	if reset := physicalReset(); reset != nil {
		return errors.Join(err, reset())
	}
	return err
}

func (p c2Port) enter() error {
	if err := p.Address(fpctl); err != nil {
		return err
	}
	if err := p.WriteData(2); err != nil {
		return err
	}
	time.Sleep(50 * time.Millisecond)
	if err := p.WriteData(4); err != nil {
		return err
	}
	time.Sleep(10 * time.Millisecond)
	if err := p.WriteData(1); err != nil {
		return err
	}
	time.Sleep(100 * time.Millisecond)
	return nil
}

// AN127 sections 3.1 and 3.2. The SB1 acknowledges the address and
// length before transferring data. A zero length byte encodes 256 bytes.
func (p c2Port) block(ctx context.Context, cmd byte, addr uint32, n int) error {
	if n < 1 || n > 256 || addr > 65536-uint32(n) {
		return fmt.Errorf("invalid C2 block at %#x of %d bytes", addr, n)
	}
	if err := p.Command(ctx, cmd); err != nil {
		return err
	}
	for _, v := range []byte{byte(addr >> 8), byte(addr), byte(n)} {
		if err := p.Send(ctx, v); err != nil {
			return err
		}
	}
	return p.Ack(ctx, "C2 block parameters")
}

func (p c2Port) readBlock(ctx context.Context, addr uint32, dst []byte) error {
	if err := p.block(ctx, blockRead, addr, len(dst)); err != nil {
		return err
	}
	if link, ok := p.Registers.(*picoLink); ok {
		return link.transfer(ctx, dst, false)
	}
	for i := range dst {
		v, err := p.Receive(ctx)
		if err != nil {
			return fmt.Errorf("address %#04x: %w", addr+uint32(i), err)
		}
		dst[i] = v
	}
	return nil
}

// Verify reads only the addresses defined in the image. A complete readback
// is also returned on a comparison failure for diagnostics.
func (d Device) Verify(ctx context.Context, part, path string) (ihex.Image, error) {
	expected, err := LoadImage(part, path)
	if err != nil {
		return nil, err
	}
	return verify(ctx, d.connect(true), expected)
}

func verify(ctx context.Context, connect connection, expected *Image) (got ihex.Image, err error) {
	err = withFlash(ctx, connect, expected.profile.Name, func(p c2Port) error {
		var e error
		got, e = p.compare(ctx, expected.data)
		return e
	})
	return got, err
}

func withSB1(ctx context.Context, connect connection, run func(c2Port) error) error {
	return withFlash(ctx, connect, "efm8sb1", run)
}

func withSB1Restart(ctx context.Context, connect connection, run, after func(c2Port) error) error {
	return flashSession(ctx, connect, "efm8sb1", run, after)
}

func withFlash(ctx context.Context, connect connection, part string, run func(c2Port) error) error {
	return flashSession(ctx, connect, part, run, nil)
}

func flashSession(ctx context.Context, connect connection, part string, run, after func(c2Port) error) error {
	return connect(func(p c2Port, id Identification) (err error) {
		expected := byte(0x25)
		if part == "efm8bb31f64g" {
			expected = 0x34
		}
		if id.DeviceID != expected {
			return fmt.Errorf("expected %s, found device %#02x", part, id.DeviceID)
		}
		if err = ctx.Err(); err != nil {
			return err
		}

		restart := true
		defer func() {
			if !restart {
				return
			}
			if e := p.restart(); e != nil {
				err = errors.Join(err, fmt.Errorf("restart target: %w", e))
			}
		}()
		if err = p.enter(); err != nil {
			return fmt.Errorf("enter C2 flash interface: %w", err)
		}
		if expected == 0x34 {
			if err = p.checkBB3(ctx); err != nil {
				return err
			}
		}
		if err = run(p); err != nil || after == nil {
			return err
		}
		// The successful programming path can take ownership of reset
		// to enter debug control without running the first instruction.
		restart = false
		return after(p)
	})
}

func (p c2Port) compare(ctx context.Context, expected ihex.Image) (got ihex.Image, err error) {
	got = make(ihex.Image, len(expected))
	var buf [256]byte
	var first uint32
	mismatches := 0
	for _, r := range expected.Ranges() {
		for addr := r.Start; addr <= r.End; {
			n := min(uint32(len(buf)), r.End-addr+1)
			if err = ctx.Err(); err != nil {
				return nil, err
			}
			if err = p.readBlock(ctx, addr, buf[:n]); err != nil {
				return nil, fmt.Errorf("read block at %#04x: %w", addr, err)
			}
			for _, v := range buf[:n] {
				got[addr] = v
				if v != expected[addr] {
					if mismatches == 0 {
						first = addr
					}
					mismatches++
				}
				addr++
			}
		}
	}
	if mismatches != 0 {
		return got, fmt.Errorf("%d of %d bytes differ, first at %#04x: flash %#02x, HEX %#02x", mismatches, len(expected), first, got[first], expected[first])
	}
	return got, nil
}

// BB3 and LB1 share C2DEVID. Read DERIVID on page zero before using
// the BB31F64G geometry (BB3 reference manual section 5.3.2).
func (p c2Port) checkBB3(ctx context.Context) error {
	if err := p.Direct(ctx, directRead, 0xad, 1); err != nil {
		return err
	}
	id, err := p.Receive(ctx)
	if err != nil {
		return err
	}
	if id < 1 || id > 4 {
		return fmt.Errorf("derivative %#02x does not match efm8bb31f64g", id)
	}
	return nil
}
