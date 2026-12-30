//go:build arm64 || amd64 || arm

package probe

import (
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

func TestGPIOABI(t *testing.T) {
	if unsafe.Sizeof(lineRequest{}) != 592 || unsafe.Sizeof(lineConfig{}) != 272 || unsafe.Sizeof(lineValues{}) != 16 || unsafe.Sizeof(termios2{}) != 44 {
		t.Fatal("unexpected Linux ioctl struct size")
	}
}
func TestDirectDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{{syscall.EACCES, "dialout"}, {syscall.ENOENT, "enable UART"}, {syscall.EBUSY, "busy"}} {
		if err := accessError("/dev/serial0", "dialout", "enable UART", tc.err); !strings.Contains(err.Error(), tc.want) {
			t.Fatal(err)
		}
	}
}
