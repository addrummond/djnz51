//go:build darwin || freebsd || dragonfly || netbsd || openbsd

package mcs51

import (
	"runtime"

	"golang.org/x/sys/unix"
)

func physicalMemory() uint64 {
	name := "hw.physmem"
	switch runtime.GOOS {
	case "darwin", "ios":
		name = "hw.memsize"
	case "openbsd", "netbsd":
		name = "hw.physmem64"
	}
	size, _ := unix.SysctlUint64(name)
	return size
}
