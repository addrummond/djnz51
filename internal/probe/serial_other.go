//go:build !darwin && !linux && !windows

package probe

import (
	"fmt"
	"os"
	"runtime"
)

func (Device) OpenConsole(int) (*os.File, error) {
	return nil, fmt.Errorf("serial console unavailable on %s", runtime.GOOS)
}

func lockPico(*os.File) error { return fmt.Errorf("Pico transport unavailable on %s", runtime.GOOS) }
