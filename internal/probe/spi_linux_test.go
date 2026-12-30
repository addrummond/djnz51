//go:build arm64 || amd64 || arm

package probe

import (
	"strings"
	"testing"
	"unsafe"
)

func TestSPITransferLayout(t *testing.T) {
	var x spiTransfer
	if unsafe.Sizeof(x) != 32 || unsafe.Offsetof(x.Speed) != 20 || unsafe.Offsetof(x.Bits) != 26 {
		t.Fatal("spi_ioc_transfer ABI mismatch")
	}
}

func TestSPIConflictingPins(t *testing.T) {
	for line := 16; line <= 21; line++ {
		d := Direct{SPI: true, Line: line}
		if _, err := d.requestLine(); err == nil || !strings.Contains(err.Error(), "conflicts with SPI1") {
			t.Errorf("GPIO%d: %v", line, err)
		}
	}
}
