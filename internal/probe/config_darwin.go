package probe

import (
	"os"
	"syscall"
	"unsafe"
)

func configure(f *os.File, baud int) error {
	// IOSSIOSPEED from IOKit/serial/ioss.h accepts rates outside termios's table.
	const iosSpeed = 0x80085402
	t := syscall.Termios{Cflag: syscall.CS8 | syscall.CREAD | syscall.CLOCAL, Ispeed: 9600, Ospeed: 9600}
	t.Cc[syscall.VMIN] = 1
	speed := uint64(baud)
	// Terminals, including PTYs, accept standard rates directly.
	switch baud {
	case 9600, 19200, 38400, 57600, 115200, 230400:
		t.Ispeed, t.Ospeed = speed, speed
	}
	conn, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	err = conn.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCSETA, uintptr(unsafe.Pointer(&t)))
		if errno == 0 && t.Ospeed != speed {
			_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, iosSpeed, uintptr(unsafe.Pointer(&speed)))
		}
	})
	if errno != 0 {
		return errno
	}
	return err
}
