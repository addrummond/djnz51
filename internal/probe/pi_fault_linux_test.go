//go:build arm64 || amd64 || arm

package probe

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/addrummond/djnz51/internal/c2wire"
)

// Suspend a separate copy of this test binary. The Pi owns C2D and
// SPI1 throughout a pause, including gaps longer than the WAIT timeout.
type pausePins struct {
	c2wire.Pins
	remaining int
}

func (p *pausePins) Pulse() error {
	if err := p.Pins.Pulse(); err != nil {
		return err
	}
	p.remaining--
	if p.remaining == 0 {
		return syscall.Kill(os.Getpid(), syscall.SIGSTOP)
	}
	return nil
}

func TestPiFrameGaps(t *testing.T) {
	// The address frame is 12 clocks. Pause during its payload, before
	// releasing C2D on the data read, at WAIT and mid-reply.
	offsets := [...]int{5, 17, 18, 23}
	gaps := [...]time.Duration{time.Millisecond, 100 * time.Millisecond, time.Second, 10 * time.Second}
	d := benchSPI(t)
	if os.Getenv("DJNZ51_PI_PAUSE") != "1" {
		t.Skip("set DJNZ51_PI_PAUSE=1 to test process suspension")
	}
	if os.Getenv("DJNZ51_PAUSE_CHILD") == "1" {
		err := d.connect(true)(func(p c2Port, id Identification) error {
			if id.DeviceID != 0x25 {
				return fmt.Errorf("expected SB1, got %x", id)
			}
			w := p.Registers.(*wire)
			pins := &pausePins{Pins: w.Pins}
			w.Pins = pins
			for range gaps {
				for _, offset := range offsets {
					pins.remaining = offset
					for i := range 100 {
						got, err := p.identity(0)
						if err != nil || got != id {
							return fmt.Errorf("pulse %d pair %d: %+v expected %+v: %v", offset, i, got, id, err)
						}
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPiFrameGaps$")
	cmd.Env = append(os.Environ(), "DJNZ51_PAUSE_CHILD=1")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	for _, gap := range gaps {
		for range offsets {
			var status syscall.WaitStatus
			var err error
			for {
				_, err = syscall.Wait4(cmd.Process.Pid, &status, syscall.WUNTRACED, nil)
				if err != syscall.EINTR {
					break
				}
			}
			if err != nil || !status.Stopped() || status.StopSignal() != syscall.SIGSTOP {
				t.Fatalf("wait: %v status %x", err, status)
			}
			time.Sleep(gap)
			if err := cmd.Process.Signal(syscall.SIGCONT); err != nil {
				t.Fatal(err)
			}
		}
		t.Log("resumed four phases after", gap)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}
