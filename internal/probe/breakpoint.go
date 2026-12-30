package probe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/addrummond/djnz51/internal/c2wire"
)

const (
	breakEnable = 0xf4
	breakStop   = c2wire.BreakStop
)

// Low bytes of the four code comparators on debug page 1.
var breakAddress = [...]byte{0x85, 0xab, 0xce, 0xd2}

type breakpointState struct {
	enable byte
	saved  [4][2]byte
	count  int
}

func (cpu debugCPU) arm(state *breakpointState, addresses []uint16) error {
	return cpu.onPage(debugPage, func() error {
		enable, err := cpu.get(breakEnable)
		if err != nil {
			return err
		}
		if enable&15 != 0 {
			return fmt.Errorf("hardware breakpoints already active (enable=%#x)", enable)
		}
		state.enable = enable
		for i, pc := range addresses {
			a := breakAddress[i]
			if err = cpu.read(directRead, a, state.saved[i][:]); err != nil {
				return err
			}
			state.count++
			if err = cpu.put(a, byte(pc)); err != nil {
				return err
			}
			if err = cpu.put(a+1, byte(pc>>8)); err != nil {
				return err
			}
		}
		return cpu.put(breakEnable, enable|byte(1<<state.count-1))
	})
}

func (cpu debugCPU) disarm(state breakpointState) error {
	return cpu.onPage(debugPage, func() error {
		err := cpu.put(breakEnable, state.enable)
		for i := range state.count {
			a := breakAddress[i]
			err = errors.Join(err, cpu.put(a, state.saved[i][0]), cpu.put(a+1, state.saved[i][1]))
		}
		return err
	})
}

var errWaitExpired = errors.New("breakpoint wait expired")

// Run at full speed until a comparator fires. Always reacquire a stopped
// CPU before touching the debug page, including after timeout or Ctrl-C.
func (s *DebugSession) runToBreak(ctx context.Context, o DebugOptions) error {
	if s.host == nil {
		return s.waitForBreak(ctx, o)
	}
	return withOutput(ctx, s.host.out, func(ctx context.Context, out io.Writer) error {
		session, h := *s, *s.host
		h.out = out
		session.host = &h
		return session.waitForBreak(ctx, o)
	})
}

func (s *DebugSession) waitForBreak(ctx context.Context, o DebugOptions) (err error) {
	cpu := s.cpu
	if s.host != nil {
		if err = s.CheckBreakpoints(o.Breakpoints); err != nil {
			return err
		}
		o.Breakpoints = append(slices.Clip(o.Breakpoints), s.host.pc)
	}
	var state breakpointState
	running := false
	defer func() {
		if running {
			if e := s.stopRunning(); e != nil {
				err = errors.Join(err, fmt.Errorf("cannot stop CPU for cleanup, breakpoints may remain active: %w", e))
				return
			}
		}
		if state.count == 0 {
			return
		}
		if e := cpu.disarm(state); e != nil {
			err = errors.Join(err, fmt.Errorf("restore hardware breakpoints: %w", e))
		}
	}()
	if len(o.Breakpoints) > 0 {
		if err = cpu.arm(&state, o.Breakpoints); err != nil {
			return err
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	running = true
	if err = cpu.SetControl(0); err != nil {
		return err
	}
	deadline := time.Now().Add(o.Timeout)
	if p, ok := cpu.Registers.(*picoLink); ok && s.host != nil {
		if o.Timeout == 0 {
			deadline = time.Time{}
		}
		err = p.service(ctx, s.host, deadline)
		if err == errPicoStopped {
			running = false
			return nil
		}
		return err
	}
	for {
		status, e := cpu.Status()
		if e != nil {
			return e
		}
		if status&breakStop != 0 {
			if err = cpu.SetControl(halted); err != nil {
				return err
			}
			running = false
			if s.host == nil {
				return nil
			}
			pc, e := cpu.ReadPC(cpu.transfer)
			if e != nil {
				return e
			}
			if pc != s.host.pc {
				return nil
			}
			var buf [128]byte
			data, e := cpu.Mailbox(cpu.transfer, s.host.length, s.host.capacity, &buf)
			if e != nil {
				return e
			}
			// The CPU resumes past the stopped instruction even with
			// the same comparator armed. Leave user breakpoints intact.
			running = true
			if err = cpu.SetControl(0); err != nil {
				return err
			}
			if err = s.host.output(data); err != nil {
				return err
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			if o.Timeout > 0 && time.Now().After(deadline) {
				return errWaitExpired
			}
			continue
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if o.Timeout > 0 && time.Now().After(deadline) {
			return errWaitExpired
		}
		time.Sleep(time.Millisecond)
	}
}

func (s *DebugSession) stopRunning() error {
	cpu := s.cpu
	status, err := cpu.Status()
	if err != nil {
		return err
	}
	if status&breakStop != 0 {
		return cpu.SetControl(halted)
	}
	ctl, err := cpu.ReadRegister(fpctl)
	if err != nil {
		return err
	}
	if ctl == halted {
		return nil
	}
	if _, pico := cpu.Registers.(*picoLink); s.host != nil && !pico {
		return cpu.haltStream()
	}
	return cpu.halt()
}
