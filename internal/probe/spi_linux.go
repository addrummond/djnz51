//go:build arm64 || amd64 || arm

package probe

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// spi-bcm2835aux asserts native CE2 for the duration of a single byte.
// Linux's GPIO-controlled chip select can stretch under preemption.
type spiPins struct {
	gpioData
	spi *os.File
	tx  uint64
}

func (d Direct) withSPIWire(run func(*wire) error) (err error) {
	const path = "/dev/spidev1.0"
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return accessError(path, "spi", "enable spi1-1cs with sudo dtoverlay spi1-1cs", err)
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return accessError(path, "spi", "", err)
	}
	driver, err := filepath.EvalSymlinks("/sys/class/spi_master/spi1/device/driver")
	if err != nil || filepath.Base(driver) != "spi-bcm2835aux" {
		return fmt.Errorf("spi-gpio requires the Raspberry Pi spi-bcm2835aux driver on SPI1 (found %q)", driver)
	}
	out, err := exec.Command("pinctrl", "get", "16").Output()
	if err != nil {
		return fmt.Errorf("check GPIO16 with Raspberry Pi pinctrl: %w", err)
	}
	if !strings.Contains(string(out), "SPI1_CE2_N") {
		return fmt.Errorf("C2CK requires GPIO16 (physical pin 36) on SPI1_CE2_N, run sudo pinctrl set 16 a4")
	}
	line, err := d.requestLine()
	if err != nil {
		return err
	}
	defer line.Close()
	// A transfer without either buffer can complete without clocking the bus.
	var zero byte
	var pin runtime.Pinner
	pin.Pin(&zero)
	defer pin.Unpin()
	pins := &spiPins{tx: uint64(uintptr(unsafe.Pointer(&zero))), gpioData: gpioData{line: line}, spi: f}
	defer func() { err = errors.Join(err, pins.Release()) }()
	return run(newWire(pins))
}

// Linux spi_ioc_transfer. Clock one byte of zeroes and discard input.
type spiTransfer struct {
	TX, RX                                         uint64
	Length, Speed                                  uint32
	Delay                                          uint16
	Bits, Change, TXWidth, RXWidth, WordDelay, Pad uint8
}

func (p *spiPins) clock(hz uint32) error {
	const message1 = 0x40206b00
	t := spiTransfer{TX: p.tx, Length: 1, Speed: hz, Bits: 8}
	if err := ioctl(p.spi, message1, unsafe.Pointer(&t)); err != nil {
		return fmt.Errorf("clock C2CK on SPI1: %w", err)
	}
	return nil
}

// Eight bits at 8 MHz give a nominal 1 µs strobe. At 200 kHz
// the same transfer holds reset for at least 40 µs (AN127 §1.5).
func (p *spiPins) Pulse() error { return p.clock(8_000_000) }

func (p *spiPins) Reset() error {
	if err := p.Release(); err != nil {
		return err
	}
	if err := p.clock(200_000); err != nil {
		return err
	}
	time.Sleep(time.Millisecond)
	return nil
}
