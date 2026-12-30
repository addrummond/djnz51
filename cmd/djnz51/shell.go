package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/addrummond/djnz51/internal/probe"
)

type debugSession interface {
	CheckBreakpoints([]uint16) error
	Execute(context.Context, probe.DebugOptions) (probe.DebugResult, error)
	Continue(context.Context, []uint16, time.Duration) (bool, error)
}

const debugHelp = `pc | regs | step [N] | iram START COUNT | xram START COUNT
break [ADDRESS]   List or add hardware breakpoints (up to four)
clear [ADDRESS]   Remove one or all breakpoints
continue          Run until a breakpoint or the configured timeout
detach            Resume and exit (also EOF or Ctrl-C)
Numbers accept decimal or 0x-prefixed hex.`

func debugShell(ctx context.Context, s debugSession, initial probe.DebugOptions, in io.Reader, out, log io.Writer) error {
	snapshot := func(o probe.DebugOptions) error {
		r, err := s.Execute(ctx, o)
		if err != nil {
			return err
		}
		return printDebug(out, o, r)
	}
	if err := snapshot(initial); err != nil {
		return err
	}
	fmt.Fprintln(log, "CPU halted. Type help for commands or detach to resume.")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lines := make(chan string)
	scanner := bufio.NewScanner(in)
	go func() {
		defer close(lines)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	breaks := initial.Breakpoints
	for {
		if _, err := fmt.Fprint(log, "(djnz51) "); err != nil {
			return err
		}
		var fields []string
		select {
		case <-ctx.Done():
			return ctx.Err()
		case line, ok := <-lines:
			if !ok {
				return scanner.Err()
			}
			fields = strings.Fields(line)
		}
		if len(fields) == 0 {
			continue
		}
		cmd, args := fields[0], fields[1:]
		var o probe.DebugOptions
		switch {
		case cmd == "help" && len(args) == 0:
			fmt.Fprintln(out, debugHelp)
			continue
		case (cmd == "detach" || cmd == "quit" || cmd == "q") && len(args) == 0:
			return nil
		case cmd == "pc" && len(args) == 0:
		case cmd == "regs" && len(args) == 0:
			o.Registers = true
		case (cmd == "step" || cmd == "s") && len(args) <= 1:
			o.Steps = 1
			if len(args) == 1 {
				n, err := debugNumber(args[0])
				if err != nil || n < 1 {
					fmt.Fprintln(log, "expected step count 1–65535")
					continue
				}
				o.Steps = n
			}
		case (cmd == "iram" || cmd == "xram") && len(args) == 2:
			dst := &o.IRAM
			if cmd == "xram" {
				dst = &o.XRAM
			}
			if err := debugRange(dst)(args[0] + ":" + args[1]); err != nil {
				fmt.Fprintln(log, err)
				continue
			}
		case (cmd == "break" || cmd == "clear") && len(args) <= 1:
			if len(args) == 0 {
				if cmd == "clear" {
					breaks = nil
				}
			} else {
				n, err := debugNumber(args[0])
				if err != nil {
					fmt.Fprintln(log, "invalid code address")
					continue
				}
				addr := uint16(n)
				if cmd == "clear" {
					i := slices.Index(breaks, addr)
					if i < 0 {
						fmt.Fprintln(log, "no such breakpoint")
						continue
					}
					breaks = slices.Delete(breaks, i, i+1)
				} else {
					next := append(breaks, addr)
					if err := (probe.DebugOptions{Breakpoints: next, Timeout: initial.Timeout}).Validate(); err != nil {
						fmt.Fprintln(log, err)
						continue
					}
					if err := s.CheckBreakpoints(next); err != nil {
						fmt.Fprintln(log, err)
						continue
					}
					breaks = next
				}
			}
			fmt.Fprintf(out, "Breakpoints: %#04x\n", breaks)
			continue
		case (cmd == "continue" || cmd == "c") && len(args) == 0:
			hit, err := s.Continue(ctx, breaks, initial.Timeout)
			if err != nil {
				return err
			}
			if hit {
				fmt.Fprintln(out, "Breakpoint")
			} else {
				fmt.Fprintln(out, "Timeout")
			}
		default:
			fmt.Fprintln(log, "Unknown command or arguments. Type help.")
			continue
		}
		if err := snapshot(o); err != nil {
			return err
		}
	}
}
