//go:build !windows

package probe

import (
	"fmt"
	"os/exec"
	"runtime"
)

func listDevices() ([]Device, error) {
	switch runtime.GOOS {
	case "darwin":
		data, err := exec.Command("/usr/sbin/ioreg", "-r", "-c", "IOUSBHostDevice", "-l", "-w0").Output()
		if err != nil {
			return nil, fmt.Errorf("ioreg: %w", err)
		}
		return parseRegistry(data), nil
	case "linux":
		return linuxDevices("/sys/bus/usb/devices")
	default:
		return nil, fmt.Errorf("probe discovery is unavailable on %s", runtime.GOOS)
	}
}
