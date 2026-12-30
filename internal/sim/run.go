// Package sim runs benchmark images on the Go 8051 CPU.
package sim

import (
	"errors"
	"fmt"
	"os"

	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/ihex"
)

// Mailbox describes the addresses of the benchmark protocol for one image.
// Ready and Done are instruction addresses. The other fields are direct RAM.
type Mailbox struct {
	Ready, Done               uint16
	Command, Sample, Response uint16
}

// Command contains a nonzero protocol operation and an optional sample.
// A workload can define any operation other than Finish as a response command.
type Command struct {
	Command, Sample byte
}

const (
	Sample byte = 1
	Reset  byte = 2
	Finish byte = 3
)

func validate(hexPath string, mailbox Mailbox, commands []Command) (ihex.Image, error) {
	if mailbox.Ready == mailbox.Done || mailbox.Ready == 0 || mailbox.Done == 0 {
		return nil, errors.New("ready and done must be distinct code addresses after reset")
	}
	if mailbox.Command > 0x7f || mailbox.Sample > 0x7f || mailbox.Response > 0x7f ||
		mailbox.Command == mailbox.Sample || mailbox.Command == mailbox.Response || mailbox.Sample == mailbox.Response {
		return nil, errors.New("mailbox must use three distinct direct RAM bytes")
	}
	for i, cmd := range commands {
		switch cmd.Command {
		case 0:
			return nil, fmt.Errorf("unknown operation %d at command %d", cmd.Command, i+1)
		case Finish:
			if i != len(commands)-1 {
				return nil, fmt.Errorf("finish must be the last command, found at command %d", i+1)
			}
		}
	}
	if len(commands) == 0 || commands[len(commands)-1].Command != Finish {
		return nil, errors.New("a finish command is required")
	}

	data, err := os.ReadFile(hexPath)
	if err != nil {
		return nil, fmt.Errorf("read simulator image: %w", err)
	}
	image, err := ihex.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("parse simulator image: %w", err)
	}
	if err := image.Validate([]ihex.Range{{Start: 0, End: 0xffff}}); err != nil {
		return nil, fmt.Errorf("validate simulator image: %w", err)
	}
	for _, address := range []uint16{0, mailbox.Ready, mailbox.Done} {
		if _, ok := image[uint32(address)]; !ok {
			return nil, fmt.Errorf("simulator image has no instruction byte at %#04x", address)
		}
	}
	return image, nil
}

// Run executes the image from reset with dirty internal RAM. It verifies
// startup, exactly one response per request, and the final stop.
func Run(hexPath string, mailbox Mailbox, commands []Command) ([]byte, error) {
	image, err := validate(hexPath, mailbox, commands)
	if err != nil {
		return nil, err
	}
	got, err := runGo(image, mailbox, commands)
	if err != nil {
		return nil, fmt.Errorf("Go simulator: %w", err)
	}
	return got, nil
}

func newCPU(image ihex.Image) *emu.CPU {
	cpu := new(emu.CPU)
	for i := range cpu.Code {
		cpu.Code[i] = 0xff
	}
	for address, b := range image {
		cpu.Code[address] = b
	}
	// Dirty RAM catches assumptions about zero initialization before C startup.
	for i := range cpu.IRAM {
		cpu.IRAM[i], cpu.XRAM[i] = 0xad, 0xad
	}
	cpu.Reset()
	return cpu
}

// Limit work per command rather than by wall time so stuck programs fail
// reproducibly, independent of host load.
const stepLimit = 1 << 22

func runGo(image ihex.Image, box Mailbox, commands []Command) ([]byte, error) {
	return RunPrepared(newCPU(image), box, commands, nil)
}

// RunPrepared drives an already reset CPU with a trusted benchmark mailbox.
// The optional observer samples instruction boundaries, including startup.
func RunPrepared(cpu *emu.CPU, box Mailbox, commands []Command, observe func()) ([]byte, error) {
	writes := 0
	until := func(pc uint16, expectedWrites int) error {
		for range stepLimit {
			if err := cpu.Step(); err != nil {
				return err
			}
			if observe != nil {
				observe()
			}
			if writes > expectedWrites {
				return fmt.Errorf("expected breakpoint at %#04x, unexpected response write at PC %#04x", pc, cpu.PC)
			}
			if cpu.PC == box.Ready || cpu.PC == box.Done {
				if pc != cpu.PC {
					return fmt.Errorf("expected breakpoint at %#04x, stopped at %#04x", pc, cpu.PC)
				}
				if writes != expectedWrites {
					return fmt.Errorf("expected response write at %#02x, stopped at %#04x", box.Response, cpu.PC)
				}
				return nil
			}
		}
		return fmt.Errorf("timed out after %d steps at PC %#04x waiting for %#04x", stepLimit, cpu.PC, pc)
	}
	if err := until(box.Ready, 0); err != nil {
		return nil, fmt.Errorf("startup: %w", err)
	}
	// Observe writes, including repeated values and indirect accesses.
	cpu.OnWrite = func(addr, _ byte) {
		if uint16(addr) == box.Response {
			writes++
		}
	}
	results := make([]byte, 0, len(commands)-1)
	for i, cmd := range commands {
		writes = 0
		cpu.IRAM[box.Command] = cmd.Command
		if cmd.Command == Finish {
			if err := until(box.Done, 0); err != nil {
				return nil, fmt.Errorf("finish: %w", err)
			}
			break
		}
		cpu.IRAM[box.Sample] = cmd.Sample
		if err := until(box.Ready, 1); err != nil {
			return nil, fmt.Errorf("command %d: %w", i+1, err)
		}
		results = append(results, cpu.IRAM[box.Response])
	}
	return results, nil
}
