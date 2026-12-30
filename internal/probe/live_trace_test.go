package probe

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

// Only for testdata/trace.c on the dedicated SB1 board. A failed command
// can leave an incomplete exchange. Never issue a debug command to recover.
func TestSB1LiveTrace(t *testing.T) {
	mode := os.Getenv("DJNZ51_SB1_TRACE")
	var cmd, addr byte
	switch mode {
	case "":
		t.Skip("requires exclusive SPI1 and trace firmware")
	case "baseline", "plain", "timer":
	case "data":
		cmd, addr = directRead, 0x31
	case "lower":
		cmd, addr = indirectRead, 0x31
	case "idata":
		cmd, addr = indirectRead, 0x81
	case "sp":
		cmd, addr = directRead, 0x81
	default:
		t.Fatal("invalid trace mode")
	}
	d := Direct{SPI: true, Chip: "/dev/gpiochip0", Line: 27}
	err := d.connect(func(p c2Port, id Identification) error {
		if id.DeviceID != 0x25 || id.Revision != 2 {
			return fmt.Errorf("unexpected target %+v", id)
		}
		if err := traceRunning(t, p); err != nil {
			return err
		}
		w := p.Registers.(*wire)
		if cmd == 0 {
			cpu := debugCPU{p, context.Background()}
			err := cpu.halt()
			if err == nil {
				if mode == "baseline" {
					err = traceSnapshot(t, cpu)
				} else {
					err = traceTiming(t, cpu, mode)
				}
			}
			t.Log("reset after controls")
			return errors.Join(err, w.Reset())
		}
		log := &traceRegisters{registers: w}
		cpu := debugCPU{newPort(log), context.Background()}
		var b [1]byte
		start := time.Now()
		err := cpu.read(cmd, addr, b[:])
		t.Logf("%s %s status polls=%d last=%02x elapsed=%v", mode, log.events, log.polls, log.last, time.Since(start))
		if err != nil {
			t.Log("incomplete exchange, releasing C2D and pulsing physical reset")
			return errors.Join(err, w.Reset())
		}
		t.Logf("value=%02x", b[0])
		return traceRunning(t, p)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func traceRunning(t *testing.T, p c2Port) error {
	s, err := p.Status()
	if err != nil {
		return err
	}
	if s&(breakStop|inBusy|outReady) != 0 {
		return fmt.Errorf("unexpected status %02x", s)
	}
	ctl, err := p.ReadRegister(fpctl)
	if err != nil {
		return err
	}
	t.Logf("status=%02x FPCTL=%02x", s, ctl)
	if ctl != 0 {
		return fmt.Errorf("expected running CPU")
	}
	return nil
}

type traceRegisters struct {
	registers
	events string
	polls  int
	last   byte
}

func (r *traceRegisters) Address(v byte) error {
	r.events += fmt.Sprintf(" AR=%02x", v)
	if v != fpdat {
		return fmt.Errorf("unexpected C2 register")
	}
	return r.registers.Address(v)
}

func (r *traceRegisters) WriteData(v byte) error {
	r.events += fmt.Sprintf(" send=%02x", v)
	return r.registers.WriteData(v)
}

func (r *traceRegisters) ReadData() (byte, error) {
	v, err := r.registers.ReadData()
	r.events += fmt.Sprintf(" receive=%02x", v)
	return v, err
}

func (r *traceRegisters) Status() (byte, error) {
	v, err := r.registers.Status()
	r.polls++
	if r.last != v || r.polls == 1 {
		r.events += fmt.Sprintf(" status=%02x", v)
	}
	r.last = v
	return v, err
}

func traceSnapshot(t *testing.T, cpu debugCPU) error {
	var a [6]byte
	var b, x [3]byte
	for _, addr := range []byte{0x30, 0x31, 0x32, 0x33, 0x34, 0x35} {
		v, e := cpu.get(addr)
		if e != nil {
			return e
		}
		t.Logf("direct[%02x]=%02x", addr, v)
	}
	if err := cpu.read(indirectRead, 0x30, a[:]); err != nil {
		return err
	}
	if err := cpu.read(indirectRead, 0x80, b[:]); err != nil {
		return err
	}
	if err := cpu.xram(cpu.transfer, 0, x[:]); err != nil {
		return err
	}
	sp, err := cpu.get(0x81)
	if err != nil {
		return err
	}
	t.Logf("DATA=%x IDATA=%x XDATA=%x SP=%02x", a, b, x, sp)
	if a[0] != 0x59 || a[2] != 0xa6 || a[3] != 0 || a[5] != 0xbd ||
		b[0] != 0x37 || b[2] != 0xc8 || x[0] != 0x1b || x[2] != 0xe4 ||
		a[1]+0x55-b[1] > 1 || a[1]+0xaa-x[1] > 1 || (sp != 0x39 && sp != 0x3b) {
		return fmt.Errorf("unexpected trace state")
	}
	return nil
}

// PCs are the two phase stores in the linked RECORDER images. Recheck
// the listing, including the DATA base, before using another compiler.
func traceTiming(t *testing.T, cpu debugCPU, mode string) error {
	start, end, base := uint16(0x48), uint16(0x10b), byte(0x2b)
	if mode == "timer" {
		start, end, base = 0x87, 0x14a, 0x33
	}
	s := DebugSession{cpu: cpu}
	if _, err := s.Execute(cpu.transfer, DebugOptions{Breakpoints: []uint16{start}, Timeout: 8 * time.Second}); err != nil {
		return err
	}
	var before traceState
	if err := cpu.read(indirectRead, base, before[:]); err != nil {
		return err
	}
	if before[10] != 0xbd || before[8] != 0 {
		return fmt.Errorf("bad start state %x", before)
	}
	rates := []int{0, 1, 10, 50, -1, -2}
	for round := range 5 {
		for i := range rates {
			rate := rates[(i+round)%len(rates)]
			if round+i > 0 {
				if _, err := s.Execute(cpu.transfer, DebugOptions{Breakpoints: []uint16{start}, Timeout: time.Second}); err != nil {
					return err
				}
			}
			if err := traceWindow(t, cpu, end, rate); err != nil {
				return err
			}
			var after traceState
			if err := cpu.read(indirectRead, base, after[:]); err != nil {
				return err
			}
			t.Logf("%s rate=%d ticks=%d max=%d late=%d state=%x", mode, rate, int(after[1])+256*int(after[2]), after[3], after[4], after)
			if err := after.checkProgress(before); err != nil {
				return err
			}
			var first, last [24]byte
			if err := cpu.read(indirectRead, 0x83, first[:]); err != nil {
				return err
			}
			if err := cpu.read(indirectRead, 0x83, last[:]); err != nil {
				return err
			}
			if err := checkRecords(after[11], after[9], after[6], first, last); err != nil {
				return err
			}
			if i+round == 0 {
				t.Logf("ring=%x", first)
			}
			before = after
		}
	}
	return nil
}

// Bytes from phase through published in struct State.
type traceState [13]byte

func (after traceState) checkProgress(before traceState) error {
	// A window produces ten samples, so two older records are lost even
	// when the host inspects the ring at every breakpoint.
	const samples = 10
	sequence := byte((int(before[9])+samples-1)%255 + 1)
	next := (before[11] + samples) & 7
	published := byte(min(255, int(before[12])+samples))
	if after[0] != 0x61 || after[5] != 0x59 || after[7] != 0xa6 || after[8] != 0 || after[10] != 0xbd ||
		after[6] != before[6]+(50000%256) || after[9] != sequence || after[11] != next || after[12] != published {
		return fmt.Errorf("unexpected progress from %x to %x", before, after)
	}
	return nil
}

func checkRecords(next, seq, counter byte, first, last [24]byte) error {
	if next >= 8 || seq == 0 {
		return fmt.Errorf("invalid ring cursor")
	}
	for age := range 8 {
		off := 3 * ((int(next) + 7 - age) & 7)
		want := byte((int(seq)+254-age)%255 + 1)
		v := counter - byte(5000*age)
		if first[off] != want || last[off] != want || first[off+1] != v || first[off+2] != v+0x55 ||
			last[off+1] != v || last[off+2] != v+0x55 {
			return fmt.Errorf("invalid record age %d: %x / %x", age, first, last)
		}
	}
	return nil
}

// Measure resume through first observed comparator hit. Only the middle
// second receives extra traffic. Never resume or disarm via an incomplete
// exchange. The caller resets the disposable target on failure.
func traceWindow(t *testing.T, cpu debugCPU, end uint16, rate int) error {
	var bp breakpointState
	if err := cpu.arm(&bp, []uint16{end}); err != nil {
		return err
	}
	start := time.Now()
	if err := cpu.SetControl(0); err != nil {
		return err
	}
	n := 0
	window := start.Add(200 * time.Millisecond)
	time.Sleep(time.Until(window))
	for rate != 0 && time.Since(window) < time.Second {
		if rate == -2 {
			if err := cpu.halt(); err != nil {
				return err
			}
			time.Sleep(50 * time.Millisecond)
			if err := cpu.SetControl(0); err != nil {
				return err
			}
			n++
			break
		}
		s, err := cpu.Status()
		if err != nil {
			return err
		}
		if s != 0 {
			return fmt.Errorf("unexpected mid-run status %02x", s)
		}
		n++
		if rate > 0 {
			time.Sleep(time.Until(window.Add(time.Duration(n) * time.Second / time.Duration(rate))))
		}
	}
	time.Sleep(time.Until(start.Add(1500 * time.Millisecond)))
	var gap time.Duration
	for {
		prev := time.Since(start)
		s, err := cpu.Status()
		if err != nil {
			return err
		}
		elapsed := time.Since(start)
		gap = max(gap, elapsed-prev)
		if s&breakStop != 0 {
			t.Logf("rate=%d count=%d elapsed=%v bracket=%v maxgap=%v", rate, n, elapsed, elapsed-prev, gap)
			break
		}
		if elapsed > 8*time.Second {
			return fmt.Errorf("missing endpoint")
		}
	}
	if err := cpu.SetControl(halted); err != nil {
		return err
	}
	if err := cpu.disarm(bp); err != nil {
		return err
	}
	pc, err := cpu.ReadPC(cpu.transfer)
	if err != nil {
		return err
	}
	if pc != end {
		return fmt.Errorf("unexpected endpoint %04x", pc)
	}
	return nil
}

// The newest slot is zero and the previous slot has sequence 255.
func TestTraceRecords(t *testing.T) {
	ring := [24]byte{
		1, 0x00, 0x55, 249, 0x48, 0x9d, 250, 0xd0, 0x25, 251, 0x58, 0xad,
		252, 0xe0, 0x35, 253, 0x68, 0xbd, 254, 0xf0, 0x45, 255, 0x78, 0xcd,
	}
	if err := checkRecords(1, 1, 0, ring, ring); err != nil {
		t.Fatal(err)
	}
	for i := range ring {
		changed := ring
		changed[i] ^= 1
		if checkRecords(1, 1, 0, ring, changed) == nil || checkRecords(1, 1, 0, changed, ring) == nil {
			t.Fatalf("missed changed byte %d", i)
		}
	}
}

// Exercise byte wrap, sequence wrap, saturated publication count and
// overwrite detection without requiring a board.
func TestTraceProgress(t *testing.T) {
	before := traceState{0x61, 0, 0, 0, 0, 0x59, 0xd0, 0xa6, 0, 250, 0xbd, 2, 250}
	after := traceState{0x61, 0, 0, 0, 0, 0x59, 0x20, 0xa6, 0, 5, 0xbd, 4, 255}
	if err := after.checkProgress(before); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{0, 5, 6, 7, 8, 9, 10, 11, 12} {
		corrupt := after
		corrupt[i] ^= 1
		if corrupt.checkProgress(before) == nil {
			t.Fatalf("missed changed state byte %d", i)
		}
	}
}
