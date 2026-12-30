package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/picoprobe"
)

func benchPico(t *testing.T) Device {
	t.Helper()
	path := os.Getenv("DJNZ51_PICO")
	if path == "" {
		t.Skip("set DJNZ51_PICO to the dedicated Pico serial port")
	}
	return Device{Pico: true, Port: path, Serial: "Pico"}
}

func counters(t *testing.T, p *picoLink) (stats [4]uint32) {
	t.Helper()
	b, err := p.request(picoprobe.Stats, nil)
	if err != nil || len(b) != 16 {
		t.Fatal("Pico counters", err)
	}
	for i := range stats {
		stats[i] = binary.LittleEndian.Uint32(b[4*i:])
	}
	return stats
}

// TestPicoSoak only reads C2DEVID and C2REVID. A duration requests a
// continuous soak, otherwise count is the number of individual C2 frames.
func TestPicoSoak(t *testing.T) {
	d := benchPico(t)
	p, err := d.openPico()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var rev byte
	err = stableIdentity(p, func(_ c2Port, id Identification) error {
		if id.DeviceID != 0x25 {
			return fmt.Errorf("expected SB1, got %#x", id.DeviceID)
		}
		rev = id.Revision
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	count := uint64(1000000)
	if arg := os.Getenv("DJNZ51_PICO_FRAMES"); arg != "" {
		count, err = strconv.ParseUint(arg, 10, 64)
		if err != nil || count == 0 || count%4 != 0 {
			t.Fatal("expected positive multiple of four")
		}
	}
	var duration time.Duration
	if arg := os.Getenv("DJNZ51_PICO_DURATION"); arg != "" {
		duration, err = time.ParseDuration(arg)
		if err != nil || duration <= 0 {
			t.Fatal("invalid duration")
		}
	}
	run := func() {
		before := counters(t, p)
		start := time.Now()
		var done uint64
		defer func() {
			after := counters(t, p)
			for i := range after {
				after[i] -= before[i]
			}
			t.Logf("frames=%d complete=%d failures=%d realignments=%d recoveries=%d elapsed=%v rate=%.0f frames/s", after[0], done, after[1], after[2], after[3], time.Since(start), float64(done)/time.Since(start).Seconds())
			if after != [4]uint32{uint32(done)} {
				t.Error("unexpected counters")
			}
		}()
		for {
			n := uint64(512)
			if duration > 0 {
				if time.Since(start) >= duration {
					break
				}
			} else {
				if done == count {
					break
				}
				n = min(n, (count-done)/4)
			}
			if _, err := p.request(picoprobe.Check, []byte{byte(n), byte(n >> 8), rev}); err != nil {
				t.Fatalf("after %d frames: %v", done, err)
			}
			done += 4 * n
		}
	}
	if os.Getenv("DJNZ51_PICO_SWEEP") == "1" {
		for _, setting := range [][2]byte{{12, 3}, {12, 6}, {24, 3}, {24, 6}, {15, 4}} {
			if _, err := p.request(picoprobe.Tune, setting[:]); err != nil {
				t.Fatal(err)
			}
			t.Logf("divider %d, sample delay %d", setting[0], setting[1])
			run()
		}
	} else {
		run()
	}
}

func loopDevice(t *testing.T) Device {
	t.Helper()
	return verifiedLoop(t, benchPico(t), "DJNZ51_PICO_LOOP")
}

func TestPicoLoop(t *testing.T) {
	checkLoop(t, loopDevice(t))
}

func TestPicoAbandon(t *testing.T) {
	d := loopDevice(t)
	ctx := t.Context()
	snapshot := func() (values [10]byte) {
		err := d.WithDebugSession(ctx, func(s *DebugSession) error {
			cpu := s.cpu
			var err error
			values[0], err = cpu.get(sfrPage)
			if err != nil {
				return err
			}
			return cpu.onPage(debugPage, func() error {
				values[1], err = cpu.get(breakEnable)
				if err != nil {
					return err
				}
				for i, a := range breakAddress {
					if err = cpu.read(directRead, a, values[2+2*i:4+2*i]); err != nil {
						return err
					}
				}
				return nil
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	before := snapshot()
	if before[1]&15 != 0 {
		t.Fatal("unrelated comparators")
	}
	for _, mode := range []string{"halted", "partial", "running", "hit"} {
		t.Run(mode, func(t *testing.T) {
			p, err := d.openPico()
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			count := counters(t, p)[3]
			if _, err = p.request(picoprobe.Begin, nil); err != nil {
				t.Fatal(err)
			}
			cpu := debugCPU{newPort(p), ctx}
			switch mode {
			case "partial":
				if err = cpu.put(sfrPage, debugPage); err == nil {
					err = cpu.put(breakAddress[0], 0x57)
				}
			case "running", "hit":
				addrs := []uint16{0x100, 0x101, 0x102, 0x103}
				if mode == "hit" {
					addrs[3] = 5
				}
				if err = cpu.arm(new(breakpointState), addrs); err == nil {
					err = cpu.SetControl(0)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			// No End command, heartbeat or host-side cleanup. A late command
			// must be refused before a fresh Hello opens another session.
			time.Sleep(picoprobe.Lease + 300*time.Millisecond)
			if _, e := p.request(picoprobe.KeepAlive, nil); e == nil || !strings.Contains(e.Error(), "expired") {
				t.Fatalf("late heartbeat: %v", e)
			}
			p.Close()
			if after := snapshot(); after != before {
				t.Fatalf("before %x after %x", before, after)
			}
			q, err := d.openPico()
			if err != nil {
				t.Fatal(err)
			}
			defer q.Close()
			if counters(t, q)[3] != count+1 {
				t.Fatal("missing recovery")
			}
		})
	}
}

func TestPicoFaults(t *testing.T) {
	if os.Getenv("DJNZ51_PICO_FAULTS") != "1" {
		t.Skip("requires c2stress firmware")
	}
	d := loopDevice(t)
	p, err := d.openPico()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	before := counters(t, p)
	for offset := byte(1); offset <= 11; offset++ {
		if _, err = p.request(picoprobe.Disturb, []byte{offset}); err != nil {
			t.Fatalf("offset %d: %v", offset, err)
		}
		if _, err = p.request(picoprobe.Check, []byte{100, 0, 2}); err != nil {
			t.Fatal(err)
		}
	}
	if counters(t, p)[2] != before[2]+11 {
		t.Fatal("missing realignments")
	}
	t.Log("all 11 offsets recovered")
	if _, err = p.request(picoprobe.Begin, nil); err != nil {
		t.Fatal(err)
	}
	cpu := debugCPU{newPort(p), t.Context()}
	if err = cpu.arm(new(breakpointState), []uint16{0x100, 0x101, 0x102, 0x103}); err != nil {
		t.Fatal(err)
	}
	if _, err = p.request(picoprobe.Disturb, []byte{0}); err != nil {
		t.Fatal(err)
	}
	if _, err = p.request(picoprobe.End, nil); err != nil {
		t.Fatal(err)
	}
	p.Close()
	if _, err = d.Debug(t.Context(), DebugOptions{Breakpoints: []uint16{3}, Timeout: time.Second}); err != nil {
		t.Fatal(err)
	}
}

// Only the second flash page is disturbed. The verified loop stays
// entirely within page zero and cannot execute the incomplete block.
func TestPicoInterruptedProgram(t *testing.T) {
	backup := os.Getenv("DJNZ51_PICO_BACKUP")
	if backup == "" {
		t.Skip("set DJNZ51_PICO_BACKUP to a new file on a disposable board")
	}
	d := loopDevice(t)
	ctx := t.Context()
	var page pageImage
	page.base = flashPage
	if err := withSB1(ctx, d.connect(true), func(p c2Port) error {
		id, e := p.derivative(ctx)
		if e != nil || id != 3 {
			return fmt.Errorf("expected derivative 03: %x %v", id, e)
		}
		return p.readPage(ctx, page.base, page.data[:])
	}); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	image := ihex.Image{}
	for i, v := range page.data {
		image[page.base+uint32(i)] = v
	}
	data, err := image.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	saved, err := LoadImage("efm8sb10f8g", backup)
	if err != nil {
		t.Fatal(err)
	}
	restore := false
	defer func() {
		if !restore {
			return
		}
		if e := d.Program(context.Background(), saved, ProgramOptions{}, io.Discard); e != nil {
			t.Errorf("restore %s: %v", backup, e)
			return
		}
		if _, e := d.Verify(context.Background(), "efm8sb10f8g", backup); e != nil {
			t.Error(e)
		}
	}()
	err = d.connect(true)(func(p c2Port, id Identification) error {
		if id.DeviceID != 0x25 {
			return fmt.Errorf("unexpected family")
		}
		if e := p.enter(); e != nil {
			return e
		}
		if e := p.prepare(ctx); e != nil {
			return e
		}
		restore = true
		if e := p.erasePage(ctx, 1); e != nil {
			return e
		}
		if e := p.block(ctx, blockWrite, page.base, 256); e != nil {
			return e
		}
		// Drop the host connection with 240 bytes still owed to the monitor.
		return p.Registers.(*picoLink).transfer(ctx, bytes.Repeat([]byte{0x5a}, 16), true)
	})
	if err != nil {
		t.Fatal(err)
	}
}
