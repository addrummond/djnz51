package probe

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

// Simplicity Link tunnels the admin console (channel zero) through
// J-Link EMUCOM. No network socket is involved.
const (
	usbTunnel    = 0x10003
	tunnelMagic  = 0xda2ada2a
	tunnelStatus = 0x0587da7a
	tunnelData   = 0x2001
	maxPoll      = 32768
)

// ErrNoAdminTunnel indicates a J-Link OB that rejects the USBT channel
// open request. Its CDC serial port can still be configured by the OS.
var ErrNoAdminTunnel = errors.New("J-Link rejected USBT admin channel (status 0x80000001)")

type tunnel struct {
	usb     io.ReadWriter
	buffer  [maxPoll + 4]byte
	pending []byte
}

func emuHeader(op byte, n int) []byte {
	h := []byte{0xee, op}
	h = binary.LittleEndian.AppendUint32(h, usbTunnel)
	return binary.LittleEndian.AppendUint32(h, uint32(n))
}

func (t *tunnel) send(kind uint16, data []byte) error {
	if len(data) > 2048-16 {
		return fmt.Errorf("USBT message too long")
	}
	frame := make([]byte, 16+len(data))
	binary.LittleEndian.PutUint32(frame, tunnelMagic)
	binary.LittleEndian.PutUint16(frame[4:], kind)
	binary.LittleEndian.PutUint16(frame[6:], uint16(len(data)))
	copy(frame[16:], data)
	var result [4]byte
	if err := exchangeUSB(t.usb, append(emuHeader(1, len(frame)), frame...), result[:]); err != nil {
		return err
	}
	if n := binary.LittleEndian.Uint32(result[:]); int(n) != len(frame) {
		if kind == 0x22 && n == 0x80000001 && len(data) > 2 && data[2] == 2 {
			return ErrNoAdminTunnel
		}
		return fmt.Errorf("USBT write %#x: status %#x", kind, n)
	}
	return nil
}

func (t *tunnel) channel(on bool) error {
	// Both control records start with a 16-bit channel and a 16-bit action.
	flow := make([]byte, 26)
	state := make([]byte, 32)
	flow[2], state[2] = 1, 2
	if on {
		flow[2], state[2] = 2, 1
		// Describe the two logical endpoints as local to this host.
		binary.LittleEndian.PutUint32(state[4:], 0x7f000001)
		binary.LittleEndian.PutUint16(state[8:], 4902)
		binary.LittleEndian.PutUint32(state[10:], 0x7f000001)
		binary.LittleEndian.PutUint16(state[14:], 49153)
	}
	if err := t.send(0x22, flow); err != nil {
		return err
	}
	return t.send(0x20, state)
}

func (t *tunnel) poll() error {
	req := emuHeader(0, maxPoll)
	if n, err := t.usb.Write(req); err != nil {
		return err
	} else if n != len(req) {
		return io.ErrShortWrite
	}
	buf := t.buffer[:]
	n, err := t.usb.Read(buf)
	if err != nil {
		return err
	}
	if n < 4 {
		return io.ErrUnexpectedEOF
	}
	size := binary.LittleEndian.Uint32(buf)
	if size > maxPoll || int(size)+4 < n {
		return fmt.Errorf("USBT read status %#x (%d bytes)", size, n)
	}
	if _, err = io.ReadFull(t.usb, buf[n:4+size]); err != nil {
		return err
	}
	return t.decode(buf[4 : 4+size])
}

func (t *tunnel) decode(data []byte) error {
	// Each poll starts with 24 bytes of status, followed by zero or
	// more frames. Replies and prompts may span several frames or polls.
	le := binary.LittleEndian
	if len(data) < 24 || le.Uint32(data) != tunnelStatus {
		return fmt.Errorf("invalid USBT status")
	}
	for data = data[24:]; len(data) > 0; {
		if len(data) < 16 || le.Uint32(data) != tunnelMagic {
			return fmt.Errorf("invalid USBT frame")
		}
		n := int(le.Uint16(data[6:]))
		if n > len(data)-16 {
			return io.ErrUnexpectedEOF
		}
		if le.Uint16(data[4:]) == tunnelData && le.Uint16(data[8:]) == 0 {
			t.pending = append(t.pending, data[16:16+n]...)
		}
		data = data[16+n:]
	}
	return nil
}

func (t *tunnel) Read(dst []byte) (int, error) {
	deadline := time.Now().Add(3 * time.Second)
	for len(t.pending) == 0 {
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("adapter console timeout")
		}
		time.Sleep(10 * time.Millisecond)
		if err := t.poll(); err != nil {
			return 0, err
		}
	}
	n := copy(dst, t.pending)
	t.pending = t.pending[n:]
	return n, nil
}
func (t *tunnel) Write(data []byte) (int, error) {
	if err := t.send(tunnelData, data); err != nil {
		return 0, err
	}
	return len(data), nil
}
