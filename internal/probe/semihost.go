package probe

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/addrummond/djnz51/internal/target"
)

// LoadSemihostImage validates both files before opening the probe. Attaching
// to an already running target relies on the caller supplying its image.
func LoadSemihostImage(path, part string) (*Image, error) {
	var m struct {
		Target      target.Profile
		Semihosting *target.Semihosting
	}
	mapping, err := os.ReadFile(path + ".map")
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(mapping, &m); err != nil {
		return nil, fmt.Errorf("semihosting map: %w", err)
	}
	dev, err := target.Parse(m.Target.Name)
	if err != nil || !dev.SupportsC2Debug() || dev.Name != m.Target.Name {
		return nil, fmt.Errorf("C2 semihosting requires an EFM8SB1 or EFM8BB31F64G image")
	}
	if part != "" && part != dev.Name {
		return nil, fmt.Errorf("-target %s conflicts with map target %s", part, dev.Name)
	}
	h := m.Semihosting
	if h == nil {
		return nil, fmt.Errorf("no semihosted output in %s.map; build with -semihosting and a reachable output call", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if h.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) {
		return nil, fmt.Errorf("semihosting map does not match %s", path)
	}
	image, err := parseImage(dev, data)
	if err != nil {
		return nil, err
	}
	op, ok := image.data[uint32(h.Breakpoint)]
	if !h.Valid(dev, op, ok) {
		return nil, fmt.Errorf("invalid semihosting breakpoint or mailbox")
	}
	image.host = h
	return image, nil
}

type hostConsole struct {
	pc               uint16
	length, capacity int
	out              io.Writer
}

func (h *hostConsole) write(cpu debugCPU) error {
	var buf [128]byte
	data, err := cpu.Mailbox(cpu.transfer, h.length, h.capacity, &buf)
	if err != nil {
		return err
	}
	return h.output(data)
}

func (h *hostConsole) output(data []byte) error {
	written, err := h.out.Write(data)
	if err == nil && written != len(data) {
		return io.ErrShortWrite
	}
	return err
}

func (s *DebugSession) EnableSemihosting(image *Image, out io.Writer) error {
	if image == nil || image.host == nil || out == nil {
		return fmt.Errorf("missing semihosting image or output")
	}
	h := image.host
	if s.bb3 != (image.profile.Name == "efm8bb31f64g") {
		return fmt.Errorf("semihosting image does not match attached MCU")
	}
	if !s.bb3 {
		err := s.cpu.onPage(15, func() error {
			id, err := s.cpu.get(0xe3)
			if err != nil {
				return err
			}
			if capacity(id) != image.profile.FlashBytes+1 {
				return fmt.Errorf("SB1 derivative %#02x does not match %s flash size", id, image.profile.Name)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	s.host = &hostConsole{uint16(h.Breakpoint), h.Length, h.Capacity, out}
	return nil
}

func (s *DebugSession) CheckBreakpoints(addresses []uint16) error {
	if s.host != nil && (len(addresses) > 3 || slices.Contains(addresses, s.host.pc)) {
		return fmt.Errorf("semihosting reserves breakpoint %#04x; up to three other breakpoints available", s.host.pc)
	}
	return nil
}

func (s *DebugSession) Stream(ctx context.Context, image *Image, out io.Writer, duration time.Duration) error {
	if err := s.EnableSemihosting(image, out); err != nil {
		return err
	}
	err := s.runToBreak(ctx, DebugOptions{Timeout: duration})
	if err == errWaitExpired || err == context.Canceled {
		return nil
	}
	if err == nil {
		return fmt.Errorf("unexpected breakpoint during semihosting")
	}
	return err
}

// Stream attaches to a running image and restores execution before waiting
// for a slow destination to finish writing the last queued bytes.
func (d Device) Stream(ctx context.Context, image *Image, out io.Writer, duration time.Duration) error {
	if out == nil {
		return fmt.Errorf("missing semihosting output")
	}
	return withOutput(ctx, out, func(ctx context.Context, out io.Writer) error {
		return attachSession(ctx, d.connect(true), debugCPU.haltStream, func(s *DebugSession) error { return s.Stream(ctx, image, out, duration) })
	})
}

// Release reset directly into debug control after verified programming.
// A normal restart followed by attach would lose early output.
func (d Device) ProgramSemihost(ctx context.Context, image *Image, options ProgramOptions, log, out io.Writer, duration time.Duration) error {
	if image == nil || image.host == nil || out == nil || options.DryRun {
		return fmt.Errorf("expected semihosted firmware to program")
	}
	return withOutput(ctx, out, func(ctx context.Context, out io.Writer) error {
		if d.Pico && !image.profile.EFM8SB1() {
			return fmt.Errorf("Pico semihosting requires EFM8SB1")
		}
		return flashSession(ctx, d.connect(true), image.profile.Name, func(p c2Port) error {
			return p.program(ctx, image.profile, image.data, options, log)
		}, func(p c2Port) error {
			if link, ok := p.Registers.(*picoLink); ok {
				return link.debug(ctx, true, func(s *DebugSession) error { return s.Stream(ctx, image, out, duration) })
			}
			cpu := debugCPU{p, context.WithoutCancel(ctx)}
			if err := cpu.resetHalted(); err != nil {
				return errors.Join(err, p.restart())
			}
			s := DebugSession{cpu: cpu, bb3: image.profile.Name == "efm8bb31f64g"}
			err := s.Stream(ctx, image, out, duration)
			return errors.Join(err, p.SetControl(0))
		})
	})
}

func (cpu debugCPU) resetHalted() error {
	if err := cpu.Address(fpctl); err != nil {
		return err
	}
	if err := cpu.WriteData(2); err != nil {
		return err
	}
	time.Sleep(50 * time.Millisecond)
	if err := cpu.haltStream(); err != nil {
		return err
	}
	pc, err := cpu.ReadPC(cpu.transfer)
	if err != nil {
		return err
	}
	if pc != 0 {
		return fmt.Errorf("expected reset vector, stopped at %#04x", pc)
	}
	return nil
}

// Standalone streaming only needs monitor access. FPCTL alone stops
// execution. Normal debugging keeps its explicit halt handshake.
func (cpu debugCPU) haltStream() error {
	return cpu.SetControl(halted)
}
