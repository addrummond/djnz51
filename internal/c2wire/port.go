package c2wire

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	FPCTL        = 0x02
	FPDAT        = 0xb4
	CommandOK    = 0x0d
	DirectRead   = 0x09
	IndirectRead = 0x0b
	BreakStop    = 4
	pcLow        = 0x20
	InBusy       = 2
	OutReady     = 1
)

type Registers interface {
	Address(byte) error
	WriteData(byte) error
	ReadData() (byte, error)
	Status() (byte, error)
}

type Port struct{ Registers }

func (p Port) ReadRegister(address byte) (byte, error) {
	if err := p.Address(address); err != nil {
		return 0, err
	}
	return p.ReadData()
}

func (p Port) Wait(ctx context.Context, mask, want byte) error {
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		status, err := p.Status()
		if err != nil {
			return err
		}
		if status&mask == want {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout waiting for C2 status & %#x == %#x (got %#x)", mask, want, status)
		}
	}
}

func (p Port) Send(ctx context.Context, v byte) error {
	if err := p.WriteData(v); err != nil {
		return err
	}
	return p.Wait(ctx, InBusy, 0)
}

func (p Port) Receive(ctx context.Context) (byte, error) {
	if err := p.Wait(ctx, OutReady, OutReady); err != nil {
		return 0, err
	}
	return p.ReadData()
}

func (p Port) Ack(ctx context.Context, step string) error {
	status, err := p.Receive(ctx)
	if err != nil {
		return fmt.Errorf("%s: %w", step, err)
	}
	if status != CommandOK {
		return fmt.Errorf("%s rejected (status %#02x)", step, status)
	}
	return nil
}

func (p Port) Command(ctx context.Context, cmd byte) error {
	if err := p.Address(FPDAT); err != nil {
		return err
	}
	if err := p.Send(ctx, cmd); err != nil {
		return err
	}
	if err := p.Ack(ctx, "command"); err != nil {
		return fmt.Errorf("C2 command %#02x: %w", cmd, err)
	}
	return nil
}

func (p Port) Direct(ctx context.Context, cmd, addr, count byte) error {
	if err := p.Command(ctx, cmd); err != nil {
		return err
	}
	if err := p.Send(ctx, addr); err != nil {
		return err
	}
	return p.Send(ctx, count)
}

func (p Port) SetControl(value byte) error {
	if err := p.Address(FPCTL); err != nil {
		return err
	}
	if err := p.WriteData(value); err != nil {
		return err
	}
	got, err := p.ReadRegister(FPCTL)
	if err != nil {
		return err
	}
	if got != value {
		return fmt.Errorf("FPCTL=%#02x, expected %#02x", got, value)
	}
	return nil
}

// The debug direct address space exposes the PC low byte first.
// AN127 section 3.6 describes the Direct Read transaction.
func (p Port) ReadPC(ctx context.Context) (uint16, error) {
	if err := p.Direct(ctx, DirectRead, pcLow, 2); err != nil {
		return 0, err
	}
	lo, err := p.Receive(ctx)
	if err != nil {
		return 0, err
	}
	hi, err := p.Receive(ctx)
	if err != nil {
		return 0, err
	}
	return uint16(lo) | uint16(hi)<<8, nil
}
func (w *Bus) Address(a byte) error    { _, err := w.Frame(3, a); return err }
func (w *Bus) WriteData(v byte) error  { _, err := w.Frame(1, v); return err }
func (w *Bus) Status() (byte, error)   { return w.Frame(2, 0) }
func (w *Bus) ReadData() (byte, error) { return w.Frame(0, 0) }

// ReadDebug reads a contiguous SB1 debug register or indirect RAM range.
func (p Port) ReadDebug(ctx context.Context, cmd, addr byte, dst []byte) error {
	if len(dst) == 0 || len(dst) > 255 || len(dst) > 256-int(addr) {
		return fmt.Errorf("invalid debug read at %#x of %d bytes", addr, len(dst))
	}
	if err := p.Direct(ctx, cmd, addr, byte(len(dst))); err != nil {
		return err
	}
	for i := range dst {
		v, err := p.Receive(ctx)
		if err != nil {
			return err
		}
		dst[i] = v
	}
	return nil
}

// Mailbox reads the length and first byte together. Never trust a length
// supplied by running firmware beyond the range validated from the map.
func (p Port) Mailbox(ctx context.Context, addr, capacity int, buf *[128]byte) ([]byte, error) {
	if addr < 128 || addr > 254 || capacity < 1 || capacity > 255-addr {
		return nil, fmt.Errorf("invalid semihosting mailbox")
	}
	if err := p.ReadDebug(ctx, IndirectRead, byte(addr), buf[:2]); err != nil {
		return nil, err
	}
	n := int(buf[0])
	if n < 1 || n > capacity {
		return nil, fmt.Errorf("invalid semihosting length %d (capacity %d); check the running image", n, capacity)
	}
	if n > 1 {
		if err := p.ReadDebug(ctx, IndirectRead, byte(addr+2), buf[2:n+1]); err != nil {
			return nil, err
		}
	}
	return buf[1 : n+1], nil
}

// RestartFPCTL asserts reset through FPCTL, then releases it with programming disabled.
func (p Port) RestartFPCTL() error {
	if err := p.Address(FPCTL); err != nil {
		return err
	}
	low := p.WriteData(2)
	time.Sleep(50 * time.Millisecond)
	return errors.Join(low, p.WriteData(0))
}
