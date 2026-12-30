package probe

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

type bulk interface {
	io.ReadWriter
	Close()
}

type Info struct {
	Firmware   string
	Millivolts uint16
}

func (d Device) Info() (Info, error) {
	b, err := openBulk(d)
	if err != nil {
		return Info{}, err
	}
	defer b.Close()
	return readInfo(b)
}

// J-Link GET_VERSION has a little-endian length prefix. GET_STATE returns
// eight bytes starting with the target reference voltage in millivolts.
func readInfo(b io.ReadWriter) (Info, error) {
	var info Info
	if _, err := b.Write([]byte{1}); err != nil {
		return info, err
	}
	var data [1024]byte
	n, err := b.Read(data[:])
	if err != nil {
		return info, err
	}
	if n < 2 {
		return info, io.ErrUnexpectedEOF
	}
	size := int(binary.LittleEndian.Uint16(data[:2]))
	if size < 1 || size > len(data)-2 || n > size+2 {
		return info, fmt.Errorf("invalid firmware length %d (%d received)", size, n)
	}
	if _, err = io.ReadFull(b, data[n:size+2]); err != nil {
		return info, err
	}
	info.Firmware, _, _ = strings.Cut(string(data[2:size+2]), "\x00")
	info.Firmware = strings.TrimSpace(info.Firmware)
	info.Millivolts, err = voltage(b)
	return info, err
}

func voltage(b io.ReadWriter) (uint16, error) {
	var state [8]byte
	if err := exchangeUSB(b, []byte{7}, state[:]); err != nil {
		return 0, fmt.Errorf("read target voltage: %w", err)
	}
	return binary.LittleEndian.Uint16(state[:]), nil
}

// exchangeUSB sends one command and consumes exactly its reply. A short
// transfer must not silently turn into the next command's response.
func exchangeUSB(b io.ReadWriter, command, reply []byte) error {
	n, err := b.Write(command)
	if err != nil {
		return err
	}
	if n != len(command) {
		return io.ErrShortWrite
	}
	n, err = b.Read(reply)
	if err != nil {
		return err
	}
	if n != len(reply) {
		return fmt.Errorf("command %#02x: got %d of %d reply bytes: %w", command[0], n, len(reply), io.ErrUnexpectedEOF)
	}
	return nil
}
