package probe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"
)

// From the audited hybrid.c listing and map. The sync PC is reached
// once per pass just before the producer switches back to single bytes.
const (
	hybridSync = 0x68
	hybridTrap = 0x111
	hybridBox  = 0x8e
)

func hybridMessages(limit int) [][]byte {
	var result [][]byte
	pos := 0
	for _, n := range []int{12, 80, 1, 35} {
		line := make([]byte, n)
		for i := range line {
			line[i] = "ABCDEFGHIJKLMNOP"[(pos+i)%16]
		}
		pos += n
		if pos < 128 {
			line[n-1] = '\n'
		}
		for len(line) > 0 {
			size := min(len(line), limit)
			result = append(result, line[:size])
			line = line[size:]
		}
	}
	return result
}

// Requires exclusive SPI1 and the testdata/hybrid.c image.
func TestSB1Hybrid(t *testing.T) {
	mode := os.Getenv("DJNZ51_SB1_HYBRID")
	switch mode {
	case "":
		t.Skip("requires dedicated SB1")
	case "split", "fixed", "prefix":
	default:
		t.Fatal("invalid hybrid mode")
	}
	d := Direct{SPI: true, Chip: "/dev/gpiochip0", Line: 27}
	err := d.connect(func(p c2Port, id Identification) error {
		if id.DeviceID != 0x25 || id.Revision != 2 {
			return fmt.Errorf("unexpected target %+v", id)
		}
		if err := traceRunning(t, p); err != nil {
			return err
		}
		cpu := debugCPU{p, context.Background()}
		err := hybridRun(t, cpu, mode)
		if err != nil {
			t.Log("resetting disposable image after failed trial")
			return errors.Join(err, p.Registers.(*wire).Reset())
		}
		return traceRunning(t, p)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func hybridRun(t *testing.T, cpu debugCPU, mode string) error {
	if err := cpu.halt(); err != nil {
		return err
	}
	s := DebugSession{cpu: cpu}
	if _, err := s.Execute(cpu.transfer, DebugOptions{Breakpoints: []uint16{hybridSync}, Timeout: time.Second}); err != nil {
		return err
	}
	var header [3]byte
	if err := cpu.read(indirectRead, hybridBox, header[:]); err != nil {
		return err
	}
	if header[1] != 64 || header[2] != 0 {
		return fmt.Errorf("unexpected sync %x", header)
	}
	seq := header[0]
	var bp breakpointState
	if err := cpu.arm(&bp, []uint16{hybridTrap}); err != nil {
		return err
	}
	for round := range 5 {
		for _, limit := range []int{1, 8, 32, 64} {
			messages := hybridMessages(limit)
			var service []time.Duration
			start := time.Now()
			for _, want := range messages {
				if err := cpu.SetControl(0); err != nil {
					return err
				}
				if err := cpu.Wait(cpu.transfer, breakStop, breakStop); err != nil {
					return err
				}
				stopped := time.Now()
				if err := cpu.SetControl(halted); err != nil {
					return err
				}
				pc, err := cpu.ReadPC(cpu.transfer)
				if err != nil {
					return err
				}
				if pc != hybridTrap {
					return fmt.Errorf("unexpected stop %04x", pc)
				}
				seq++
				if err := hybridRead(cpu, mode, seq, limit, want); err != nil {
					return err
				}
				service = append(service, time.Since(stopped))
			}
			elapsed := time.Since(start)
			slices.Sort(service)
			t.Logf("round=%d limit=%d stops=%d elapsed=%s bytes/s=%.1f service median=%s max=%s", round, limit, len(service), elapsed, 128/elapsed.Seconds(), service[len(service)/2], service[len(service)-1])
		}
	}
	if err := cpu.disarm(bp); err != nil {
		return err
	}
	if err := cpu.SetControl(0); err != nil {
		return err
	}
	time.Sleep(100 * time.Millisecond)
	if err := traceRunning(t, cpu.c2Port); err != nil {
		return err
	}
	if err := cpu.halt(); err != nil {
		return err
	}
	if err := cpu.read(indirectRead, hybridBox, header[:]); err != nil {
		return err
	}
	t.Logf("detached sequence %d -> %d", seq, header[0])
	if header[0] == seq {
		return fmt.Errorf("no detached progress observed")
	}
	return cpu.SetControl(0)
}

// Fixed transfers include the unused tail on a short flush. Split
// transfers pay for a second command but request only valid bytes.
func hybridRead(cpu debugCPU, mode string, seq byte, limit int, want []byte) error {
	var box [67]byte
	count := 3
	switch mode {
	case "fixed":
		count += limit
	case "prefix":
		count++ // Include the first byte. Every flush has at least one.
	}
	if err := cpu.read(indirectRead, hybridBox, box[:count]); err != nil {
		return err
	}
	if [3]byte(box[:3]) != [3]byte{seq, byte(limit), byte(len(want))} {
		return fmt.Errorf("header %x, expected seq=%d limit=%d length=%d", box[:3], seq, limit, len(want))
	}
	data := box[3 : 3+box[2]]
	if count < 3+len(data) {
		if err := cpu.read(indirectRead, hybridBox+byte(count), data[count-3:]); err != nil {
			return err
		}
	}
	if !bytes.Equal(data, want) {
		return fmt.Errorf("seq %d: got %q want %q", seq, data, want)
	}
	return nil
}

func TestHybridMailbox(t *testing.T) {
	for _, mode := range []string{"fixed", "split", "prefix"} {
		m := &monitor{ctl: halted}
		cpu := debugCPU{newPort(m), context.Background()}
		var seq byte
		for limit, stops := range map[int]int{1: 128, 8: 18, 32: 7, 64: 5} {
			messages := hybridMessages(limit)
			if len(messages) != stops {
				t.Fatalf("limit %d: %d stops", limit, len(messages))
			}
			for _, want := range messages {
				seq++
				box := m.ram[hybridBox:]
				box[0], box[1], box[2] = seq, byte(limit), byte(len(want))
				copy(box[3:], want)
				if err := hybridRead(cpu, mode, seq, limit, want); err != nil {
					t.Fatal(mode, err)
				}
				for _, i := range []int{0, 1, 2, 2 + len(want)} {
					box[i] ^= 1
					if hybridRead(cpu, mode, seq, limit, want) == nil {
						t.Fatalf("%s: missed corrupt byte %d", mode, i)
					}
					box[i] ^= 1
				}
			}
		}
	}
}
