package probe

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/addrummond/djnz51/internal/picoprobe"
)

// EFM8 execution control. FPCTL and FPDAT are shared with the flash
// interface, but the flash entry and restart sequences both reset the CPU.
const (
	debugHalt = 1
	debugStep = 0
	halted    = 1
)

type MemoryRange struct{ Start, Count int }

type DebugOptions struct {
	Steps       int
	Registers   bool
	IRAM, XRAM  MemoryRange
	Breakpoints []uint16
	Timeout     time.Duration
}

type DebugResult struct {
	PCs        []uint16
	Registers  *CPURegisters
	IRAM, XRAM []byte
}

func (o DebugOptions) Validate() error {
	if o.Steps < 0 || o.Steps > 65535 {
		return fmt.Errorf("expected 0–65535 instruction steps")
	}
	for i, r := range []MemoryRange{o.IRAM, o.XRAM} {
		limit := 256
		if i == 1 {
			limit = 4096
		}
		if r.Start < 0 || r.Start >= limit || r.Count < 0 || r.Count > limit-r.Start {
			return fmt.Errorf("RAM range exceeds 0x00–%#x", limit-1)
		}
	}
	if len(o.Breakpoints) > 4 {
		return fmt.Errorf("debugger supports four hardware breakpoints")
	}
	for i, b := range o.Breakpoints {
		if b >= 0xfa00 || slices.Contains(o.Breakpoints[:i], b) {
			return fmt.Errorf("invalid or duplicate breakpoint %#x", b)
		}
	}
	if len(o.Breakpoints) > 0 && o.Timeout <= 0 {
		return fmt.Errorf("breakpoint timeout must be positive")
	}
	return nil
}

// Debug buffers the trace and final snapshot so slow output cannot stall the target.
func (d Device) Debug(ctx context.Context, o DebugOptions) (DebugResult, error) {
	return debugTarget(ctx, d.connect(true), o)
}

func debugTarget(ctx context.Context, connect connection, o DebugOptions) (result DebugResult, err error) {
	if err = o.Validate(); err != nil {
		return result, err
	}
	err = withDebugSession(ctx, connect, func(s *DebugSession) error {
		return s.execute(ctx, o, &result)
	})
	return result, err
}

// DebugSession owns a stopped target. Use it synchronously inside WithDebugSession.
type DebugSession struct {
	cpu  debugCPU
	host *hostConsole
	bb3  bool
}

func (d Device) WithDebugSession(ctx context.Context, run func(*DebugSession) error) error {
	return withDebugSession(ctx, d.connect(true), run)
}

func withDebugSession(ctx context.Context, connect connection, run func(*DebugSession) error) error {
	return attachSession(ctx, connect, debugCPU.halt, run)
}

func attachSession(ctx context.Context, connect connection, halt func(debugCPU) error, run func(*DebugSession) error) error {
	return connect(func(p c2Port, id Identification) (err error) {
		if id.DeviceID == 0x34 {
			if _, ok := p.Registers.(*picoLink); ok {
				return fmt.Errorf("BB3 debugging requires a non-Pico transport")
			}
		} else if id.DeviceID != 0x25 {
			return fmt.Errorf("unsupported C2 debug device %#02x", id.DeviceID)
		}
		status, err := p.Status()
		if err != nil {
			return err
		}
		if status&breakStop != 0 {
			return fmt.Errorf("target already stopped at a breakpoint, leaving it untouched")
		}
		ctl, err := p.ReadRegister(fpctl)
		if err != nil {
			return err
		}
		if ctl != 0 {
			return fmt.Errorf("expected running target (FPCTL=%#02x), leaving it untouched", ctl)
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if link, ok := p.Registers.(*picoLink); ok {
			return link.debug(ctx, false, run)
		}
		defer func() {
			if e := p.SetControl(0); e != nil {
				err = errors.Join(err, fmt.Errorf("resume failed, CPU may remain halted: %w", e))
			}
		}()
		// Never abandon a command mid-transfer. C2 replies would remain queued.
		cpu := debugCPU{p, context.WithoutCancel(ctx)}
		if err = halt(cpu); err != nil {
			return fmt.Errorf("halt: %w", err)
		}
		if err = ctx.Err(); err != nil {
			return err
		}

		s := &DebugSession{cpu: cpu, bb3: id.DeviceID == 0x34}
		if s.bb3 {
			if err = cpu.onPage(0, func() error { return p.checkBB3(cpu.transfer) }); err != nil {
				return err
			}
		}
		return run(s)
	})
}

// Execute steps and samples the target without releasing it between commands.
func (s *DebugSession) Execute(ctx context.Context, o DebugOptions) (r DebugResult, err error) {
	if err = o.Validate(); err != nil {
		return r, err
	}
	err = s.execute(ctx, o, &r)
	return r, err
}

func (s *DebugSession) execute(ctx context.Context, o DebugOptions, result *DebugResult) (err error) {
	cpu := s.cpu
	if len(o.Breakpoints) > 0 || o.XRAM.Count > 0 {
		if err = s.checkMemory(o); err != nil {
			return err
		}
	}
	if len(o.Breakpoints) > 0 {
		if err = s.runToBreak(ctx, o); err != nil {
			if err == errWaitExpired {
				return fmt.Errorf("no hardware breakpoint hit within %s", o.Timeout)
			}
			return err
		}
	}
	for i := 0; i <= o.Steps; i++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		if i > 0 {
			if link, ok := cpu.Registers.(*picoLink); ok {
				_, err = link.request(picoprobe.DebugStep, nil)
			} else {
				err = cpu.Command(cpu.transfer, debugStep)
			}
			if err != nil {
				return fmt.Errorf("step %d: %w", i, err)
			}
		}
		if err = cpu.waitHalted(cpu.transfer); err != nil {
			return fmt.Errorf("stop %d: %w", i, err)
		}
		pc, e := cpu.ReadPC(cpu.transfer)
		if e != nil {
			return fmt.Errorf("read PC at stop %d: %w", i, e)
		}
		if i == 0 && len(o.Breakpoints) > 0 && !slices.Contains(o.Breakpoints, pc) {
			return fmt.Errorf("unexpected stop at PC=%#04x", pc)
		}
		// Service a step that lands on the NOP immediately. Continue
		// resumes past it, and repeated snapshots must not print twice.
		if i > 0 && s.host != nil && pc == s.host.pc {
			if err = s.host.write(cpu); err != nil {
				return err
			}
		}
		result.PCs = append(result.PCs, pc)
		if err = ctx.Err(); err != nil {
			return err
		}
	}
	return cpu.inspect(ctx, o, result)
}

// Continue steps past a matching current breakpoint with comparators disarmed.
// A single step can itself arrive at another breakpoint, including a self-loop.
func (s *DebugSession) Continue(ctx context.Context, addresses []uint16, timeout time.Duration) (bool, error) {
	o := DebugOptions{Breakpoints: addresses, Timeout: timeout}
	if err := o.Validate(); err != nil {
		return false, err
	}
	if timeout <= 0 {
		return false, fmt.Errorf("timeout must be positive")
	}
	cpu := s.cpu
	if len(addresses) > 0 {
		if err := s.checkMemory(o); err != nil {
			return false, err
		}
		pc, err := cpu.ReadPC(cpu.transfer)
		if err != nil {
			return false, err
		}
		if slices.Contains(addresses, pc) {
			r, err := s.Execute(ctx, DebugOptions{Steps: 1})
			if err != nil {
				return false, err
			}
			if slices.Contains(addresses, r.PCs[1]) {
				return true, nil
			}
		}
	}
	err := s.runToBreak(ctx, o)
	if err == errWaitExpired {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	pc, err := cpu.ReadPC(cpu.transfer)
	if err != nil {
		return false, err
	}
	if !slices.Contains(addresses, pc) {
		return false, fmt.Errorf("unexpected stop at PC=%#04x", pc)
	}
	return true, nil
}

type debugCPU struct {
	c2Port
	transfer context.Context
}

func (cpu debugCPU) ReadPC(ctx context.Context) (uint16, error) {
	if link, ok := cpu.Registers.(*picoLink); ok {
		var b [2]byte
		err := link.readDebug(directRead, 0x20, b[:])
		return uint16(b[0]) | uint16(b[1])<<8, err
	}
	return cpu.Port.ReadPC(ctx)
}

func (p c2Port) SetControl(v byte) error {
	if link, ok := p.Registers.(*picoLink); ok {
		_, err := link.request(picoprobe.Control, []byte{v})
		return err
	}
	return p.Port.SetControl(v)
}

func (cpu debugCPU) halt() error {
	if link, ok := cpu.Registers.(*picoLink); ok {
		_, err := link.request(picoprobe.Halt, nil)
		return err
	}
	if err := cpu.SetControl(halted); err != nil {
		return err
	}
	if err := cpu.Command(cpu.transfer, debugHalt); err != nil {
		return err
	}
	// Halt returns a second byte after the command acknowledgement.
	_, err := cpu.Receive(cpu.transfer)
	return err
}

func (p c2Port) waitHalted(ctx context.Context) error {
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		status, err := p.Status()
		if err != nil {
			return err
		}
		// A stop indicated by the C2 address register must be latched in FPCTL.
		if status&breakStop != 0 {
			return p.SetControl(halted)
		}
		ctl, err := p.ReadRegister(fpctl)
		if err != nil {
			return err
		}
		if ctl == halted {
			return nil
		}
		if ctl != 0 || time.Now().After(deadline) {
			return fmt.Errorf("CPU did not halt (FPCTL=%#02x)", ctl)
		}
	}
}
