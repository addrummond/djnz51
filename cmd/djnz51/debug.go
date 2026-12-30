package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/addrummond/djnz51/internal/probe"
)

func debugNumber(s string) (int, error) {
	base := 10
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		base = 16
		s = s[2:]
	}
	n, err := strconv.ParseUint(s, base, 16)
	return int(n), err
}

func debugRange(r *probe.MemoryRange) func(string) error {
	return func(s string) error {
		a, n, ok := strings.Cut(s, ":")
		start, e1 := debugNumber(a)
		count, e2 := debugNumber(n)
		if !ok || e1 != nil || e2 != nil || count == 0 || start+count > 4096 {
			return fmt.Errorf("expected START:COUNT within 0x00–0xfff")
		}
		*r = probe.MemoryRange{Start: start, Count: count}
		return nil
	}
}

func runDebug(args []string, out, log io.Writer) error {
	fs := flag.NewFlagSet("c2 debug", flag.ContinueOnError)
	fs.SetOutput(log)
	var opts c2Options
	opts.flags(fs)
	sn := fs.String("sn", "", "USB serial number")
	semi := fs.Bool("semihosting", false, "service C2 stdout while debugging firmware.hex interactively")
	interactive := fs.Bool("interactive", false, "keep the CPU stopped between terminal commands")
	web := fs.String("web", "", "serve a hardware debugger using a matching .hex.html listing")
	var o probe.DebugOptions
	fs.IntVar(&o.Steps, "steps", 0, "instructions to execute after stopping (0–65535)")
	fs.BoolVar(&o.Registers, "regs", false, "show registers at the final stop")
	fs.Func("iram", "internal RAM START:COUNT, decimal or 0x hex", debugRange(&o.IRAM))
	fs.Func("xram", "on-chip XRAM START:COUNT, decimal or 0x hex", debugRange(&o.XRAM))
	fs.Func("break", "stop at a code address (repeat up to four times)", func(s string) error {
		n, err := debugNumber(s)
		if err != nil {
			return err
		}
		o.Breakpoints = append(o.Breakpoints, uint16(n))
		return nil
	})
	fs.DurationVar(&o.Timeout, "timeout", 5*time.Second, "maximum wait for a breakpoint")
	fs.Usage = func() {
		fmt.Fprintln(log, "Usage: djnz51 c2 debug [options]\nTemporarily halt a running EFM8SB1 or EFM8BB31F64G, optionally run to a breakpoint and step, then resume.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	var image *probe.Image
	if *semi {
		if !*interactive || fs.NArg() != 1 {
			return fmt.Errorf("use -interactive -semihosting firmware.hex")
		}
		var err error
		image, err = probe.LoadSemihostImage(fs.Arg(0), "")
		if err != nil {
			return err
		}
	} else if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments for c2 debug")
	}
	if err := o.Validate(); err != nil {
		return err
	}
	if (*interactive || *web != "") && o.Timeout <= 0 {
		return fmt.Errorf("timeout must be positive")
	}
	if *web != "" && (*interactive || o.Steps != 0 || o.Registers || o.IRAM.Count != 0 || o.XRAM.Count != 0 || len(o.Breakpoints) != 0) {
		return fmt.Errorf("-web uses the listing controls for inspection, steps and breakpoints")
	}
	d, err := opts.device(*sn)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *interactive {
		return d.WithDebugSession(ctx, func(s *probe.DebugSession) error {
			if image != nil {
				if err := s.EnableSemihosting(image, out); err != nil {
					return err
				}
				fmt.Fprintln(log, "Semihosting active. Three user breakpoints available.")
			}
			return debugShell(ctx, s, o, os.Stdin, out, log)
		})
	}
	if *web != "" {
		return serveDebug(ctx, d, *web, o.Timeout, log)
	}
	result, err := d.Debug(ctx, o)
	return errors.Join(err, printDebug(out, o, result))
}

func printDebug(out io.Writer, o probe.DebugOptions, result probe.DebugResult) error {
	for i, pc := range result.PCs {
		if _, err := fmt.Fprintf(out, "%d\tPC=0x%04X\n", i, pc); err != nil {
			return err
		}
	}
	if r := result.Registers; r != nil {
		if _, err := fmt.Fprintf(out, "A=%02X B=%02X PSW=%02X SP=%02X DPTR=%04X\nBank %d R0–R7: % X\n", r.A, r.B, r.PSW, r.SP, r.DPTR, (r.PSW>>3)&3, r.R); err != nil {
			return err
		}
	}
	dump := func(name string, start int, data []byte) error {
		for i := 0; i < len(data); i += 16 {
			if _, err := fmt.Fprintf(out, "%s %02X: % X\n", name, start+i, data[i:min(i+16, len(data))]); err != nil {
				return err
			}
		}
		return nil
	}
	if err := dump("IRAM", o.IRAM.Start, result.IRAM); err != nil {
		return err
	}
	return dump("XRAM", o.XRAM.Start, result.XRAM)
}
