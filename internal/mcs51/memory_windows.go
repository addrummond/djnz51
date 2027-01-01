package mcs51

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func physicalMemory() uint64 {
	// MEMORYSTATUSEX begins with two DWORDs followed by seven DWORDLONGs.
	var status struct {
		length, load uint32
		total        uint64
		rest         [6]uint64
	}
	status.length = uint32(unsafe.Sizeof(status))
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")
	if proc.Find() != nil {
		return 0
	}
	if ok, _, _ := proc.Call(uintptr(unsafe.Pointer(&status))); ok == 0 {
		return 0
	}
	return status.total
}
