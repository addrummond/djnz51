//go:build amd64 || arm64 || arm

package probe

import (
	"os"
	"syscall"
	"unsafe"
)

// Linux asm-generic termios2 supports arbitrary rates via BOTHER.
type termios2 struct {
	Iflag, Oflag, Cflag, Lflag uint32
	Line                       uint8
	Cc                         [19]uint8
	Ispeed, Ospeed             uint32
}

const tcsets2 = 0x402c542b

func configure(f *os.File, baud int) error {
	const bother = 0x1000
	var t termios2
	t.Cflag = syscall.CS8 | syscall.CREAD | syscall.CLOCAL | bother
	t.Cc[syscall.VMIN] = 1
	t.Ispeed, t.Ospeed = uint32(baud), uint32(baud)
	return ioctl(f, tcsets2, unsafe.Pointer(&t))
}

func ioctl(f *os.File, op uintptr, data unsafe.Pointer) error {
	conn, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	err = conn.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, op, uintptr(data))
	})
	if errno != 0 {
		return errno
	}
	return err
}
