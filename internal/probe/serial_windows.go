package probe

import (
	"fmt"
	"math"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func comPath(port string) (string, error) {
	name := strings.TrimPrefix(strings.ToUpper(port), `\\.\`)
	number, ok := strings.CutPrefix(name, "COM")
	if !ok || number == "" || number[0] == '0' || strings.Trim(number, "0123456789") != "" {
		return "", fmt.Errorf("expected a Windows serial port such as COM4, got %q", port)
	}
	return `\\.\` + name, nil
}

func (d Device) OpenConsole(baud int) (*os.File, error) {
	if d.Direct != nil {
		return d.Direct.openConsole(baud)
	}
	path, err := comPath(d.Port)
	if err != nil {
		return nil, err
	}
	if baud <= 0 || uint64(baud) > math.MaxUint32 {
		return nil, fmt.Errorf("invalid baud rate %d", baud)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// Exclusive access protects the C2 bus. Overlapped I/O lets Go cancel
	// a pending read or write when the Pico request deadline expires.
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", d.Port, err)
	}
	if err := configureCOM(h, uint32(baud)); err != nil {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("configure %s: %w", d.Port, err)
	}
	return os.NewFile(uintptr(h), d.Port), nil
}

func configureCOM(h windows.Handle, baud uint32) error {
	var state windows.DCB
	state.DCBlength = uint32(unsafe.Sizeof(state))
	if err := windows.GetCommState(h, &state); err != nil {
		return err
	}
	const binaryMode = 1
	state.Flags = binaryMode | windows.DTR_CONTROL_ENABLE | windows.RTS_CONTROL_ENABLE
	state.BaudRate, state.ByteSize = baud, 8
	state.Parity, state.StopBits = windows.NOPARITY, windows.ONESTOPBIT
	if err := windows.SetCommState(h, &state); err != nil {
		return err
	}
	// Return buffered bytes immediately, otherwise wait for the first byte.
	// A short Pico reply must not wait for the entire read buffer to fill.
	return windows.SetCommTimeouts(h, &windows.CommTimeouts{
		ReadIntervalTimeout:        math.MaxUint32,
		ReadTotalTimeoutMultiplier: math.MaxUint32,
		ReadTotalTimeoutConstant:   math.MaxInt32,
	})
}

// CreateFile already claims the port with share mode zero.
func lockPico(*os.File) error { return nil }
