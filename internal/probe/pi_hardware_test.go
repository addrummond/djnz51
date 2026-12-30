package probe

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"
)

func benchSPI(t *testing.T) Device {
	t.Helper()
	if os.Getenv("DJNZ51_PI_SPI1") != "efm8sb10f8g" {
		t.Skip("requires dedicated Pi SPI1 and SB10")
	}
	return Device{Direct: &Direct{SPI: true, Chip: "/dev/gpiochip0", Line: 27}}
}

// Each register transaction consists of two frames, address and data.
// Keep the same file descriptors open to measure the wire path.
func TestPiIdentity(t *testing.T) {
	d := benchSPI(t)
	arg := os.Getenv("DJNZ51_PI_READS")
	if arg == "" {
		t.Skip("set DJNZ51_PI_READS to run the ID soak")
	}
	n, err := strconv.Atoi(arg)
	if err != nil || n < 2 || n > 5000000 {
		t.Fatal("DJNZ51_PI_READS must be in 2..5000000")
	}
	times := make([]time.Duration, n)
	err = d.connect(true)(func(p c2Port, id Identification) error {
		if id.DeviceID != 0x25 {
			return fmt.Errorf("unexpected device %x", id)
		}
		expected := [2]byte{id.DeviceID, id.Revision}
		start := time.Now()
		for i := range n {
			now := time.Now()
			v, e := p.ReadRegister(byte(i % 2))
			times[i] = time.Since(now)
			if e != nil || v != expected[i%2] {
				return fmt.Errorf("read %d got %x want %x: %v", i, v, expected[i%2], e)
			}
			if (i+1)%100000 == 0 {
				t.Logf("%d reads in %s", i+1, time.Since(start))
			}
		}
		t.Logf("%d frames in %s", 2*n, time.Since(start))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(times)
	t.Logf("register latency median %s p99 %s max %s", times[n/2], times[n*99/100], times[n-1])
}

func TestPiLoop(t *testing.T) {
	checkLoop(t, verifiedLoop(t, benchSPI(t), "DJNZ51_PI_LOOP"))
}
