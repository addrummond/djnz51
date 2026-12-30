//go:build linux && (amd64 || arm64)

package probe

import (
	"fmt"
	"io"
	"os"
	"syscall"
	"unsafe"
)

// Linux usbdevice_fs.h, using the 64-bit asm-generic ioctl layout.
// Closing the descriptor releases the interface without detaching CDC.
type linuxBulk struct {
	file    *os.File
	in, out uint32
}

func openBulk(d Device) (bulk, error) {
	ep, err := findEndpoints("/sys/bus/usb/devices", d.Serial)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(ep.path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	const claimInterface = 0x8004550f
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), claimInterface, uintptr(unsafe.Pointer(&ep.number))); e != 0 {
		f.Close()
		return nil, fmt.Errorf("claim USB interface %d: %w", ep.number, e)
	}
	return &linuxBulk{f, ep.in, ep.out}, nil
}

func (b *linuxBulk) transfer(ep uint32, p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	const bulkTransfer = 0xc0185502
	req := struct {
		Endpoint, Length, Timeout uint32
		Data                      *byte
	}{ep, uint32(len(p)), 2000, &p[0]}
	n, _, err := syscall.Syscall(syscall.SYS_IOCTL, b.file.Fd(), bulkTransfer, uintptr(unsafe.Pointer(&req)))
	if err != 0 {
		return 0, fmt.Errorf("USB bulk endpoint %#x: %w", ep, err)
	}
	if n == 0 {
		return 0, io.ErrNoProgress
	}
	return int(n), nil
}

func (b *linuxBulk) Close() { b.file.Close() }

func (b *linuxBulk) Read(p []byte) (int, error) { return b.transfer(b.in, p) }

func (b *linuxBulk) Write(p []byte) (int, error) { return b.transfer(b.out, p) }
