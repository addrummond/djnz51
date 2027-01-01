//go:build !darwin && !freebsd && !dragonfly && !netbsd && !openbsd && !linux && !windows

package mcs51

func physicalMemory() uint64 { return 0 }
