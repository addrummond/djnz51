//go:build darwin || linux

package probe

import (
	"fmt"
	"os"
	"syscall"
)

// OpenConsole opens the VCOM without waiting for modem carrier. Configure
// the same descriptor used for reads so the port stays open across reset.
func (d Device) OpenConsole(baud int) (*os.File, error) {
	if d.Direct != nil {
		return d.Direct.openConsole(baud)
	}
	if d.Port == "" {
		return nil, fmt.Errorf("probe %s has no VCOM port", d.Serial)
	}
	if baud <= 0 {
		return nil, fmt.Errorf("invalid baud rate %d", baud)
	}
	f, err := os.OpenFile(d.Port, os.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if err := configure(f, baud); err != nil {
		f.Close()
		return nil, fmt.Errorf("configure %s at %d baud: %w", d.Port, baud, err)
	}
	return f, nil
}

// Avoid overlapping clients interleaving frames on a single C2 bus.
func lockPico(f *os.File) error {
	raw, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	err = raw.Control(func(fd uintptr) { _, _, errno = syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCEXCL, 0) })
	if errno != 0 {
		return errno
	}
	return err
}
