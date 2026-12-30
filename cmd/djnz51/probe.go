package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/addrummond/djnz51/internal/probe"
)

func runC2(args []string, out, log io.Writer) error {
	fs := flag.NewFlagSet("c2", flag.ContinueOnError)
	fs.SetOutput(log)
	fs.Usage = func() {
		fmt.Fprintln(log, `Usage: djnz51 c2 <command> [options]
  probe     Identify C2 targets and control a Simplicity Link
  reset     Reset the target via C2CK (Pi or Pico)
  debug     Inspect or step a running EFM8SB1 or EFM8BB31F64G and set hardware breakpoints
  flash     Program and verify EFM8SB1 or EFM8BB31F64G flash over USB or UART/GPIO
  verify    Compare EFM8SB1 or EFM8BB31F64G flash with an Intel HEX image
  console   Stream UART, C2D or semihosted stdout`)
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch fs.Arg(0) {
	case "probe":
		return runProbe(fs.Args()[1:], out, log)
	case "reset":
		return runTargetReset(fs.Args()[1:], out, log)
	case "debug":
		return runDebug(args[1:], out, log)
	case "verify":
		return runVerify(fs.Args()[1:], out, log)
	case "console", "flash":
		return runHardware(fs.Arg(0), fs.Args()[1:], out, log)
	default:
		fs.Usage()
		return fmt.Errorf("expected a c2 command")
	}
}

func runTargetReset(args []string, out, log io.Writer) error {
	fs := flag.NewFlagSet("c2 reset", flag.ContinueOnError)
	fs.SetOutput(log)
	var opts c2Options
	opts.flags(fs)
	fs.Usage = func() {
		fmt.Fprintln(log, "Usage: djnz51 c2 reset -transport {spi-gpio|uart-gpio|pico} [options]")
		fmt.Fprintln(log, "Pulse C2CK before identifying the target. This restarts execution and clears SB1 breakpoints.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments for c2 reset")
	}
	if opts.transport == "usb" {
		return fmt.Errorf("target reset requires -transport spi-gpio, uart-gpio or pico")
	}
	d, err := opts.device("")
	if err != nil {
		return err
	}
	id, err := d.ResetTarget()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Sent C2CK reset via %s: %s device 0x%02x revision 0x%02x\n", d.Serial, id.Family(), id.DeviceID, id.Revision)
	return err
}

func selectProbe(sn string) (probe.Device, error) {
	devices, err := probe.List()
	if err != nil {
		return probe.Device{}, err
	}
	return probe.Select(devices, sn)
}

func runProbe(args []string, out, log io.Writer) error {
	const usage = `Usage: djnz51 c2 probe <command> [options]
  list                     List USB adapters and serial ports
  info                     Show firmware and reported voltage
  dbgmode [MCU|OUT]        Query or route kit debugging with Simplicity Commander
  target [-transport TYPE] Identify the target over usb, pico, uart-gpio or spi-gpio
  reset                    Reboot the adapter, interrupting target power
  power [on|off|cycle]     Query or switch target power
  vcom [-baud rate]        Query or temporarily configure the adapter UART
Use -sn SERIAL after the command to select an adapter.
Only enable power when the debugger is the target's sole supply.`
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(log, usage)
		if len(args) == 0 {
			return fmt.Errorf("expected a probe command")
		}
		return flag.ErrHelp
	}
	name, args := args[0], args[1:]
	fs := flag.NewFlagSet("c2 probe "+name, flag.ContinueOnError)
	fs.SetOutput(log)
	var opts c2Options
	var sn, action string
	var selectC2 bool
	var baud int
	if name != "list" {
		fs.StringVar(&sn, "sn", "", "USB serial number")
	}
	switch name {
	case "list", "info", "reset":
	case "dbgmode":
		fs.Usage = func() {
			fmt.Fprintln(log, "Usage: djnz51 c2 probe dbgmode [MCU|OUT] [-sn SERIAL]\nUse Simplicity Commander to select the onboard MCU or external debug header. Omit the mode to query.")
		}
	case "target":
		opts.flags(fs)
		fs.BoolVar(&selectC2, "select-c2", false, "select C2 if needed, restoring a previously active interface")
	case "vcom":
		fs.IntVar(&baud, "baud", 0, "temporary adapter UART rate (omit to query)")
	case "power":
		fs.Usage = func() {
			fmt.Fprintln(log, "Usage: djnz51 c2 probe power [on|off|cycle] [-sn SERIAL]\nOnly enable power when the debugger is the target's sole supply.")
		}
	default:
		return fmt.Errorf("unknown probe command %q\n%s", name, usage)
	}
	// Allow an action on either side of -sn.
	hasAction := name == "dbgmode" || name == "power"
	if hasAction && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if hasAction && action == "" && fs.NArg() == 1 {
		action = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments for probe %s", name)
	}
	if name == "power" && action != "" && action != "on" && action != "off" && action != "cycle" {
		return fmt.Errorf("expected power on, off or cycle")
	}
	if name == "dbgmode" {
		action = strings.ToUpper(action)
		if action != "" && action != "MCU" && action != "OUT" {
			return fmt.Errorf("expected MCU or OUT")
		}
	}
	if name == "list" {
		devices, err := probe.List()
		if err != nil {
			return err
		}
		for _, d := range devices {
			fmt.Fprintf(out, "%s\tSilicon Labs J-Link OB\t%s\n", d.Serial, d.Port)
		}
		return nil
	}
	var d probe.Device
	var err error
	if name == "target" {
		if opts.transport != "usb" && selectC2 {
			return fmt.Errorf("-select-c2 applies only to USB adapters")
		}
		d, err = opts.device(sn)
	} else {
		d, err = selectProbe(sn)
	}
	if err != nil {
		return err
	}
	var result string
	switch name {
	case "dbgmode":
		return runDebugMode(d.Serial, action, out, log)
	case "info":
		info, err := d.Info()
		if err != nil {
			return err
		}
		result = fmt.Sprintf("%s\t%s\t%d mV", d.Serial, info.Firmware, info.Millivolts)
	case "target":
		id, err := d.Identify(selectC2)
		if err != nil {
			return err
		}
		result = fmt.Sprintf("%s\tC2\t%s\tdevice 0x%02x\trevision 0x%02x", d.Serial, id.Family(), id.DeviceID, id.Revision)
		if id.Millivolts != 0 {
			result += fmt.Sprintf("\t%d mV", id.Millivolts)
		}
	case "reset":
		err = d.Reset()
		result = "Restarted adapter " + d.Serial
	case "power":
		result, err = d.Power(action)
	case "vcom":
		result, err = d.VCOM(baud)
	}
	if err == nil {
		fmt.Fprintln(out, result)
	}
	return err
}

// The SLSTK2022A rejects the USBT admin tunnel. Only mux selection
// uses Commander. C2 access goes directly through the selected probe.
func runDebugMode(serial, mode string, out, log io.Writer) error {
	path, err := exec.LookPath("commander")
	if err != nil && runtime.GOOS == "darwin" {
		path, err = exec.LookPath("/Applications/Simplicity Studio.app/Contents/Eclipse/developer/adapter_packs/commander/Commander.app/Contents/MacOS/commander")
	}
	if err != nil {
		return fmt.Errorf("add Simplicity Commander to PATH to query or switch kit mode: %w", err)
	}
	args := []string{"adapter", "dbgmode"}
	if mode != "" {
		args = append(args, mode)
	}
	args = append(args, "-s", serial)
	cmd := exec.Command(path, args...)
	cmd.Stdout, cmd.Stderr = out, log
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Simplicity Commander dbgmode: %w", err)
	}
	return nil
}

func runHardware(name string, args []string, out, log io.Writer) error {
	fs := flag.NewFlagSet("c2 "+name, flag.ContinueOnError)
	fs.SetOutput(log)
	var opts c2Options
	opts.flags(fs)
	var part, path string
	var options probe.ProgramOptions
	stdout := fs.String("stdout", "", "capture stdout: c2d (Pi or Pico) or semihosting")
	semi := fs.Bool("semihosting", false, "read C2 stdout using firmware.hex and its .map")
	console := name == "console"
	if console {
		fs.StringVar(&path, "port", "", "serial device path (skip adapter discovery and configuration)")
	} else {
		fs.StringVar(&part, "target", "", "exact EFM8SB1 or EFM8BB31F64G part name")
		fs.BoolVar(&options.DryRun, "dry-run", false, "read and plan pages without erasing or programming")
		fs.BoolVar(&options.Rewrite, "rewrite", false, "also erase and rewrite identical pages")
		fs.BoolVar(&console, "console", false, "capture serial output (uart-gpio starts after upload)")
		fs.Usage = func() {
			fmt.Fprintln(log, "Usage: djnz51 c2 flash (-target part | -semihosting) [options] firmware.hex")
			fs.PrintDefaults()
		}
	}
	sn := fs.String("sn", "", "USB serial number")
	baud := fs.Int("baud", 115200, "console baud rate (also temporary USB adapter rate)")
	duration := fs.Duration("duration", 0, "capture duration after programming (default until interrupted)")
	send := fs.Bool("stdin", false, "transmit stdin while receiving (unavailable on uart-gpio)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *duration < 0 || *baud <= 0 {
		return fmt.Errorf("expected positive baud and nonnegative duration")
	}
	c2d := *stdout == "c2d"
	switch *stdout {
	case "":
	case "semihosting":
		*semi = true
	case "c2d":
		if part == "efm8bb31f64g" {
			return fmt.Errorf("-stdout=c2d requires EFM8SB1")
		}
		if *semi || options.DryRun || (opts.transport != "spi-gpio" && opts.transport != "uart-gpio" && opts.transport != "pico") {
			return fmt.Errorf("-stdout=c2d requires spi-gpio, uart-gpio or pico without -semihosting or -dry-run")
		}
		var conflict string
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "port", "baud", "stdin":
				conflict = f.Name
			}
		})
		if conflict != "" {
			return fmt.Errorf("-stdout=c2d cannot be combined with -%s", conflict)
		}
		console = true
	default:
		return fmt.Errorf("unknown -stdout %q", *stdout)
	}
	if *semi {
		if fs.NArg() != 1 {
			return fmt.Errorf("-semihosting requires one firmware.hex and its adjacent .map")
		}
		serial := false
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "port", "console", "baud", "stdin":
				serial = true
			}
		})
		if serial || options.DryRun {
			return fmt.Errorf("-semihosting cannot be combined with serial options or -dry-run")
		}
		image, err := probe.LoadSemihostImage(fs.Arg(0), part)
		if err != nil {
			return err
		}
		d, err := opts.device(*sn)
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if name == "flash" {
			return d.ProgramSemihost(ctx, image, options, log, out, *duration)
		}
		return d.Stream(ctx, image, out, *duration)
	}
	if !console && (*send || *duration != 0 || *baud != 115200) {
		return fmt.Errorf("serial options require -console")
	}
	if options.DryRun && *send {
		return fmt.Errorf("-stdin cannot be used with -dry-run")
	}
	var image *probe.Image
	var err error
	if name == "flash" {
		if fs.NArg() != 1 || part == "" {
			return fmt.Errorf("expected -target part and one firmware.hex")
		}
		image, err = probe.LoadImage(part, fs.Arg(0))
		if err != nil {
			return err
		}
	} else if fs.NArg() != 0 {
		return fmt.Errorf("unexpected console arguments")
	}
	d := probe.Device{Port: path}
	if opts.transport == "uart-gpio" && *send {
		return fmt.Errorf("uart-gpio is receive-only: UART TX drives C2CK, so serial input would reset the target")
	}
	if path != "" && (opts.transport == "pico" || opts.pico != "") {
		return fmt.Errorf("use -transport pico -pico DEVICE without -port")
	}
	if path != "" && opts.transport != "usb" {
		return fmt.Errorf("use -uart instead of -port with -transport %s", opts.transport)
	}
	if path != "" && *sn != "" {
		return fmt.Errorf("choose either -port or -sn")
	}
	if path == "" {
		d, err = opts.device(*sn)
		if err != nil {
			return err
		}
		if console && d.Direct == nil && !d.Pico {
			if _, err = d.VCOM(*baud); err != nil && !(d.Port != "" && errors.Is(err, probe.ErrNoAdminTunnel)) {
				return fmt.Errorf("configure adapter UART: %w", err)
			}
		}
	}
	var port *os.File
	var captured chan error
	// Only uart-gpio uses the same UART for clock and reception at
	// different rates. Switch to the console only after releasing C2.
	program := func() error {
		if name != "flash" {
			return nil
		}
		action := "Programming"
		if options.DryRun {
			action = "Planning"
		}
		fmt.Fprintf(log, "%s %s via C2 on %s\n", action, part, d.Serial)
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return d.Program(ctx, image, options, log)
	}
	if c2d {
		if d.Pico {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return d.PicoC2DConsole(ctx, *duration, image, options, log, out)
		}
		if err := program(); err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return d.Direct.C2DConsole(ctx, out, *duration)
	}
	var input io.Reader
	if *send {
		input = os.Stdin
	}
	if d.Pico && console {
		if *baud < 1200 || *baud > 115200 {
			return fmt.Errorf("Pico UART requires 1200–115200 baud")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		fmt.Fprintf(log, "%s at %d baud, 8N1\n", d.Port, *baud)
		return d.PicoConsole(ctx, *baud, *duration, image, options, log, out, input)
	}
	if opts.transport == "uart-gpio" {
		if err := program(); err != nil {
			return err
		}
	}
	if console {
		port, err = d.OpenConsole(*baud)
		if err != nil {
			return err
		}
		defer port.Close()
		captured = make(chan error, 1)
		go func() { _, err := io.Copy(out, port); captured <- err }()
		fmt.Fprintf(log, "%s at %d baud, 8N1\n", d.Port, *baud)
	}
	if opts.transport != "uart-gpio" {
		err = program()
		if err != nil {
			if console {
				port.Close()
				<-captured
			}
			return err
		}
	}
	if !console {
		return nil
	}
	return stream(port, input, captured, *duration)
}

// EOF on stdin finishes transmission while reception continues. The CLI owns
// stdin and can exit even when a terminal read is still waiting for a line.
func stream(port io.ReadWriteCloser, input io.Reader, captured <-chan error, duration time.Duration) error {
	var failed chan error
	if input != nil {
		failed = make(chan error, 1)
		go func() {
			if _, err := io.Copy(port, input); err != nil {
				failed <- fmt.Errorf("serial transmit: %w", err)
			}
		}()
	}
	var timeout <-chan time.Time
	if duration > 0 {
		timer := time.NewTimer(duration)
		defer timer.Stop()
		timeout = timer.C
	}
	select {
	case err := <-captured:
		return err
	case err := <-failed:
		port.Close()
		<-captured
		return err
	case <-timeout:
		port.Close()
		err := <-captured
		if errors.Is(err, os.ErrClosed) {
			return nil
		}
		return err
	}
}
