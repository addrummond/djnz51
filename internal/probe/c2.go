package probe

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/addrummond/djnz51/internal/c2wire"
)

const (
	interfaceC2         = 6
	availableInterfaces = 0xff
	currentInterface    = 0xfe
)

func targetInterface(b io.ReadWriter, op byte) (uint32, error) {
	var reply [4]byte
	if err := exchangeUSB(b, []byte{0xc7, op}, reply[:]); err != nil {
		return 0, fmt.Errorf("J-Link interface %#x: %w", op, err)
	}
	return binary.LittleEndian.Uint32(reply[:]), nil
}

type registers = c2wire.Registers
type c2Port struct{ c2wire.Port }

func newPort(r registers) c2Port { return c2Port{Port: c2wire.Port{Registers: r}} }

// C2 commands carry byte counts for each direction and a trailing
// signed status. Each operation here transfers a single register byte.
type usbC2 struct{ usb io.ReadWriter }

func (p usbC2) write(op, value byte) error {
	var status [4]byte
	if err := exchangeUSB(p.usb, []byte{0x17, op, 1, 0, 0, value}, status[:]); err != nil {
		return err
	}
	if rc := int32(binary.LittleEndian.Uint32(status[:])); rc < 0 {
		return fmt.Errorf("C2 write operation %d: status %d", op, rc)
	}
	return nil
}
func (p usbC2) read(op byte) (byte, error) {
	var reply [5]byte
	if err := exchangeUSB(p.usb, []byte{0x17, op, 0, 1, 0}, reply[:]); err != nil {
		return 0, err
	}
	if rc := int32(binary.LittleEndian.Uint32(reply[1:])); rc < 0 {
		return 0, fmt.Errorf("C2 read operation %d: status %d", op, rc)
	}
	return reply[0], nil
}
func (p usbC2) Address(a byte) error    { return p.write(3, a) }
func (p usbC2) WriteData(v byte) error  { return p.write(1, v) }
func (p usbC2) ReadData() (byte, error) { return p.read(0) }
func (p usbC2) Status() (byte, error)   { return p.read(2) }

// Identification describes the two read-only C2 identity registers. The
// derivative (package and flash size) is not encoded in the family ID.
type Identification struct {
	DeviceID, Revision byte
	Millivolts         uint16
}

// C2DEVID values from the C2 interface chapters of the EFM8 manuals.
func (id Identification) Family() string {
	switch id.DeviceID {
	case 0x25:
		return "EFM8SB1"
	case 0x28:
		return "EFM8UB2"
	case 0x32:
		return "EFM8UB1"
	case 0x34:
		return "EFM8BB3/EFM8LB1"
	}
	return "unknown"
}

type operation func(c2Port, Identification) error
type connection func(operation) error

func (d Device) connect(selectC2 bool) connection {
	return func(run operation) error {
		if d.Pico {
			p, err := d.openPico()
			if err != nil {
				return err
			}
			defer p.Close()
			return stableIdentity(p, run)
		}
		if d.Direct != nil {
			return d.Direct.connect(run)
		}
		b, err := openBulk(d)
		if err != nil {
			return err
		}
		defer b.Close()
		return withC2(b, selectC2, run)
	}
}

func (d Device) Identify(selectC2 bool) (Identification, error) {
	var result Identification
	err := d.connect(selectC2)(func(_ c2Port, id Identification) error {
		result = id
		return nil
	})
	return result, err
}

// Keep C2 selected through the entire operation, including target restart.
func withC2(b io.ReadWriter, selectC2 bool, run operation) (err error) {
	var id Identification
	mask, err := targetInterface(b, availableInterfaces)
	if err != nil {
		return err
	}
	if mask&(1<<interfaceC2) == 0 {
		return fmt.Errorf("probe does not advertise C2 (interface mask %#x)", mask)
	}
	id.Millivolts, err = voltage(b)
	if err != nil {
		return err
	}
	if id.Millivolts < 1800 || id.Millivolts > 3600 {
		return fmt.Errorf("target reference %d mV outside Simplicity Link range 1800–3600 mV", id.Millivolts)
	}
	active, err := targetInterface(b, currentInterface)
	if err != nil {
		return err
	}
	if active != interfaceC2 {
		// A freshly connected Simplicity Link may report zero even
		// when JTAG (interface zero) is absent from the mask.
		unset := active == 0 && mask&1 == 0
		if !unset && (active >= 32 || mask&(1<<active) == 0) {
			return fmt.Errorf("unrecognized active interface %#x", active)
		}
		if !selectC2 {
			return fmt.Errorf("interface %d active, use -select-c2 for an EFM8 wired for C2", active)
		}
		if !unset {
			defer func() {
				if e := selectInterface(b, byte(active)); e != nil {
					err = errors.Join(err, fmt.Errorf("restore interface %d: %w", active, e))
				}
			}()
		}
		if err = selectInterface(b, interfaceC2); err != nil {
			return err
		}
	}
	return newPort(usbC2{b}).identify(id.Millivolts, run)
}

func (p c2Port) identify(mv uint16, run operation) error {
	id, err := p.identity(mv)
	if err != nil {
		return err
	}
	return run(p, id)
}

func (p c2Port) identity(mv uint16) (Identification, error) {
	id := Identification{Millivolts: mv}
	var err error
	id.DeviceID, err = p.ReadRegister(0)
	if err != nil {
		return id, err
	}
	if id.DeviceID == 0xff || id.DeviceID == 0 {
		return id, fmt.Errorf("invalid C2 device ID %#02x, check target power and wiring", id.DeviceID)
	}
	id.Revision, err = p.ReadRegister(1)
	return id, err
}

func selectInterface(b io.ReadWriter, want byte) error {
	if _, err := targetInterface(b, want); err != nil {
		return err
	}
	active, err := targetInterface(b, currentInterface)
	if err != nil {
		return err
	}
	if active != uint32(want) {
		return fmt.Errorf("requested interface %d, got %d", want, active)
	}
	return nil
}
