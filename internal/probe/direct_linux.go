//go:build arm64 || amd64 || arm

package probe

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/addrummond/djnz51/internal/c2wire"
)

// Linux GPIO character device ABI v2, linux/gpio.h.
type lineConfig struct {
	Flags   uint64
	Count   uint32
	Padding [5]uint32
	Attrs   [10]struct {
		ID, Padding uint32
		Value, Mask uint64
	}
}
type lineRequest struct {
	Offsets       [64]uint32
	Label         [32]byte
	Config        lineConfig
	Lines, Events uint32
	Padding       [5]uint32
	FD            int32
}
type lineValues struct{ Bits, Mask uint64 }

const (
	getLine      = 0xc250b407
	setConfig    = 0xc110b40d
	getValues    = 0xc010b40e
	setValues    = 0xc010b40f
	lineInput    = 4
	lineOutput   = 8
	outputValues = 2
)

type uartPins struct {
	uart *os.File
	gpioData
}

type gpioData struct {
	line           *os.File
	driving, level bool
}

func accessError(path, group, hint string, err error) error {
	switch {
	case errors.Is(err, os.ErrPermission):
		return fmt.Errorf("%s: check membership of the %s group and log in again: %w", path, group, err)
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("%s: %s: %w", path, hint, err)
	case errors.Is(err, syscall.EBUSY), errors.Is(err, syscall.EWOULDBLOCK):
		return fmt.Errorf("%s is busy, close other clients: %w", path, err)
	}
	return fmt.Errorf("%s: %w", path, err)
}

func (d Direct) openUART() (*os.File, error) {
	const hint = "enable the UART hardware in raspi-config, disable serial login and reboot"
	path, err := filepath.EvalSymlinks(d.UART)
	if err != nil {
		return nil, accessError(d.UART, "dialout", hint, err)
	}
	consoles, err := os.ReadFile("/proc/consoles")
	if err != nil {
		return nil, fmt.Errorf("cannot check active serial consoles: %w", err)
	}
	for _, line := range strings.Split(string(consoles), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == filepath.Base(path) {
			return nil, fmt.Errorf("%s is a system console: %s", path, hint)
		}
	}
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, accessError(path, "dialout", hint, err)
	}
	// Taking Fd on a nonblocking os.File can change its blocking mode.
	raw, err := f.SyscallConn()
	if err == nil {
		var lockErr error
		err = raw.Control(func(fd uintptr) { lockErr = syscall.Flock(int(fd), syscall.LOCK_EX|syscall.LOCK_NB) })
		if err == nil {
			err = lockErr
		}
	}
	if err != nil {
		f.Close()
		return nil, accessError(path, "dialout", hint, err)
	}
	return f, nil
}

func (d Direct) openConsole(baud int) (*os.File, error) {
	f, err := d.openUART()
	if err != nil {
		return nil, err
	}
	if err = configure(f, baud); err != nil {
		f.Close()
		return nil, fmt.Errorf("set %s to %d baud: %w", d.UART, baud, err)
	}
	return f, nil
}

func (d Direct) requestLine() (*os.File, error) {
	return d.inputLine(0)
}

func (d Direct) openEdges() (*os.File, error) {
	const rising, falling, pullUp = 1 << 4, 1 << 5, 1 << 8
	return d.inputLine(rising | falling | pullUp)
}

func (d Direct) inputLine(flags uint64) (*os.File, error) {
	if d.SPI && d.Line >= 16 && d.Line <= 21 {
		return nil, fmt.Errorf("GPIO %d conflicts with SPI1, use a separate -c2d line", d.Line)
	}
	if d.Chip == "/dev/gpiochip0" && (d.Line == 14 || d.Line == 15) && d.UART == "/dev/serial0" {
		return nil, fmt.Errorf("GPIO %d conflicts with the Pi UART, use a separate -c2d line", d.Line)
	}
	if d.Line < 0 || uint64(d.Line) > 0xffffffff {
		return nil, fmt.Errorf("invalid C2D GPIO offset %d", d.Line)
	}
	chip, err := os.Open(d.Chip)
	if err != nil {
		return nil, accessError(d.Chip, "gpio", "check -gpiochip and GPIO character device support", err)
	}
	defer chip.Close()
	var req lineRequest
	req.Lines = 1
	req.Offsets[0] = uint32(d.Line)
	req.Config.Flags = lineInput | flags
	copy(req.Label[:], "djnz51 C2D")
	if err = ioctl(chip, getLine, unsafe.Pointer(&req)); err != nil {
		if errors.Is(err, syscall.EINVAL) {
			return nil, fmt.Errorf("%s: check -c2d %d against the GPIO offsets listed by gpioinfo: %w", d.Chip, d.Line, err)
		}
		if errors.Is(err, syscall.ENOTTY) {
			return nil, fmt.Errorf("%s requires GPIO v2 (Linux 5.10 or newer): %w", d.Chip, err)
		}
		return nil, accessError(fmt.Sprintf("%s GPIO %d (check gpioinfo for its owner)", d.Chip, d.Line), "gpio", "check -c2d", err)
	}
	if flags != 0 {
		// Let the Go poller interrupt a quiet capture on cancellation.
		if err := syscall.SetNonblock(int(req.FD), true); err != nil {
			syscall.Close(int(req.FD))
			return nil, err
		}
	}
	return os.NewFile(uintptr(req.FD), "C2D"), nil
}

func (d Direct) withWire(run func(*wire) error) (err error) {
	if d.SPI {
		return d.withSPIWire(run)
	}
	f, err := d.openUART()
	if err != nil {
		return err
	}
	defer f.Close()
	line, err := d.requestLine()
	if err != nil {
		return err
	}
	defer line.Close()
	var saved termios2
	const tcgets2 = 0x802c542a
	if err = ioctl(f, tcgets2, unsafe.Pointer(&saved)); err != nil {
		return fmt.Errorf("read UART settings: %w", err)
	}
	defer func() { err = errors.Join(err, ioctl(f, tcsets2, unsafe.Pointer(&saved))) }()
	if err = configure(f, 1000000); err != nil {
		return fmt.Errorf("configure %s for a 1 Mbaud C2 clock: %w", d.UART, err)
	}
	pins := &uartPins{uart: f, gpioData: gpioData{line: line}}
	if err = pins.drain(); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, pins.Release()) }()
	return run(newWire(pins))
}

// At 1 Mbaud, 8N1 0xff generates one 1 us low start bit and nine high
// bits. The peripheral finishes each pulse even if Linux preempts us.
func (p *uartPins) Pulse() error {
	if n, err := p.uart.Write([]byte{0xff}); err != nil {
		return fmt.Errorf("clock C2CK: %w", err)
	} else if n != 1 {
		return fmt.Errorf("short C2 clock write")
	}
	return p.drain()
}
func (p *uartPins) drain() error {
	const tiocsergetlsr = 0x5459
	return c2wire.Poll("C2CK UART transmitter", "check UART configuration and competing writers", func() (bool, error) {
		var status uint32
		if err := ioctl(p.uart, tiocsergetlsr, unsafe.Pointer(&status)); err != nil {
			return false, fmt.Errorf("C2CK requires a hardware UART with transmitter-empty reporting: %w", err)
		}
		return status&1 != 0, nil
	})
}

// AN127 §1.5.1 requires at least 20 µs low and 2 µs high. Explicit
// break control avoids interrupting a blocking TCSBRK during suspension.
// A scheduling delay can safely extend either part of a reset.
func (p *uartPins) Reset() error {
	if err := p.Release(); err != nil {
		return err
	}
	const (
		tiocsbrk = 0x5427
		tioccbrk = 0x5428
	)
	setBreak := func(op uintptr) error {
		for {
			err := ioctl(p.uart, op, nil)
			if !errors.Is(err, syscall.EINTR) {
				return err
			}
		}
	}
	if err := setBreak(tiocsbrk); err != nil {
		return fmt.Errorf("assert C2CK reset: %w", err)
	}
	time.Sleep(time.Millisecond)
	if err := setBreak(tioccbrk); err != nil {
		return fmt.Errorf("release C2CK reset: %w", err)
	}
	time.Sleep(time.Millisecond)
	return nil
}

func (p *gpioData) Drive(high bool) error {
	var v lineValues
	v.Mask = 1
	if high {
		v.Bits = 1
	}
	if !p.driving {
		cfg := lineConfig{Flags: lineOutput, Count: 1}
		cfg.Attrs[0].ID = outputValues
		cfg.Attrs[0].Value = v.Bits
		cfg.Attrs[0].Mask = 1
		if err := ioctl(p.line, setConfig, unsafe.Pointer(&cfg)); err != nil {
			return fmt.Errorf("drive C2D: %w", err)
		}
		p.driving = true
	} else if high != p.level {
		if err := ioctl(p.line, setValues, unsafe.Pointer(&v)); err != nil {
			return fmt.Errorf("write C2D: %w", err)
		}
	}
	p.level = high
	return nil
}
func (p *gpioData) Release() error {
	if !p.driving {
		return nil
	}
	cfg := lineConfig{Flags: lineInput}
	if err := ioctl(p.line, setConfig, unsafe.Pointer(&cfg)); err != nil {
		return fmt.Errorf("release C2D: %w", err)
	}
	p.driving = false
	return nil
}
func (p *gpioData) Sample() (bool, error) {
	v := lineValues{Mask: 1}
	err := ioctl(p.line, getValues, unsafe.Pointer(&v))
	if err != nil {
		return false, fmt.Errorf("sample C2D: %w", err)
	}
	return v.Bits&1 != 0, nil
}
