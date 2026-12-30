package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/addrummond/djnz51/internal/debug51"
	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/peripheral"
	"github.com/addrummond/djnz51/internal/target"
)

type hot struct {
	PC uint16
	*debug51.Counter
}

func runSim(args []string, out io.Writer) error {
	return simulate(args, out, os.Stderr)
}

func simulate(args []string, out, diagnostics io.Writer) error {
	fs := flag.NewFlagSet("djnz51 sim", flag.ContinueOnError)
	name := fs.String("target", "", "device name (defaults to map target with -console)")
	list := fs.Bool("list-targets", false, "list supported devices and exit")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: djnz51 sim -target name [options] firmware.hex")
		fs.PrintDefaults()
	}
	console := fs.Bool("console", false, "write firmware output to stdout and profile to stderr")
	source := fs.String("source", "all", "console source: all, semihosting or a plugin channel")
	plugin := fs.String("sim-plugin", "", "override the peripheral WASM module")
	var ports peripheral.Console
	fs.Func("input", "queue channel=text for a plugin (repeatable)", func(v string) error {
		name, text, ok := strings.Cut(v, "=")
		if !ok || name == "" {
			return fmt.Errorf("expected channel=text")
		}
		ports.Inputs = append(ports.Inputs, peripheral.Input{Name: name, Text: text})
		return nil
	})
	fs.Func("uart-input", "alias for -input uart=text", func(v string) error {
		ports.Inputs = append(ports.Inputs, peripheral.Input{Name: "uart", Text: v})
		return nil
	})
	steps := fs.Uint64("steps", 100000, "maximum CPU steps, including interrupt entries")
	top := fs.Int("top", 20, "number of hottest addresses (0 for all)")
	asJSON := fs.Bool("json", false, "write a complete machine-readable profile")
	m := new(debug51.Machine)
	fs.Func("break", "stop before address (decimal or 0x-prefixed, repeatable)", func(value string) error {
		n, err := strconv.ParseUint(value, 0, 16)
		if err != nil {
			return err
		}
		m.Break[n] = true
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *list {
		target.List(out)
		return nil
	}
	if fs.NArg() != 1 || *top < 0 {
		return fmt.Errorf("expected one HEX file and a nonnegative -top")
	}
	var meta struct {
		Target      target.Profile
		Semihosting *target.Semihosting
		ImageSHA256 string
		Code        map[string]int
		Interrupts  []mcs51.Interrupt
	}
	mapping, mapErr := os.ReadFile(fs.Arg(0) + ".map")
	if mapErr == nil {
		mapErr = json.Unmarshal(mapping, &meta)
	}
	if *console {
		ports.Source = *source
		if *source == "all" || *source == "semihosting" || *name == "" {
			if mapErr != nil && (!os.IsNotExist(mapErr) || *name == "") {
				return fmt.Errorf("console map: %w", mapErr)
			}
			if *name == "" {
				*name = meta.Target.Name
			}
		}
	} else if *source != "all" {
		return fmt.Errorf("-source requires -console")
	}
	dev, err := target.Parse(*name)
	if err != nil {
		return err
	}
	m.CPU.Target = dev
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	image, err := ihex.Parse(data)
	if err != nil {
		return err
	}
	for i := range m.CPU.Code {
		m.CPU.Code[i] = 0xff
	}
	for addr, b := range image {
		if addr >= uint32(dev.FlashBytes) {
			return fmt.Errorf("code address 0x%X outside usable flash on %s", addr, dev.Name)
		}
		m.Loaded[addr] = true
		m.CPU.Code[addr] = b
	}
	module := peripheral.Default(dev)
	if *plugin != "" {
		module, err = os.ReadFile(*plugin)
		if err != nil {
			return err
		}
		if len(module) == 0 {
			return fmt.Errorf("empty peripheral plugin")
		}
	}
	m.Reset()
	if mapErr != nil || meta.Target.Name != dev.Name || meta.ImageSHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) {
		meta.Interrupts = nil
		meta.Code = nil
	}
	halts := mcs51.HaltPCs(meta.Code)
	for _, pc := range halts {
		m.Break[pc] = true
	}
	for _, irq := range meta.Interrupts {
		if irq.Vector >= 0 && irq.Vector < 256 && irq.Priority >= 0 && irq.Priority < dev.PriorityLevels() {
			m.PriorityCheck[2*irq.Vector] = byte(irq.Priority + 1)
		}
	}
	if len(ports.Inputs) != 0 && module == nil {
		return fmt.Errorf("input requires a peripheral plugin")
	}
	var semihost *target.Semihosting
	var outputErr error
	if *console {
		if (*source == "all" || *source == "semihosting") && meta.Target.Name != "" && meta.Target.Name != dev.Name {
			return fmt.Errorf("console map target %s conflicts with %s", meta.Target.Name, dev.Name)
		}
		if (*source == "all" || *source == "semihosting") && meta.Semihosting != nil {
			if meta.Semihosting.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) {
				return fmt.Errorf("semihosting map does not match %s", fs.Arg(0))
			}
			semihost = meta.Semihosting
			if err := m.SetSemihosting(semihost); err != nil {
				return err
			}
		} else if *source == "semihosting" || module == nil {
			return fmt.Errorf("no console source: named channels require a peripheral plugin and semihosting requires a matching .map")
		}
		stdout := out
		out = diagnostics
		m.Output = func(_ debug51.Source, b byte) {
			if outputErr != nil {
				return
			}
			_, outputErr = stdout.Write([]byte{b})
		}
	}
	var hit bool
	if module == nil {
		hit, err = m.Run(*steps, false)
	} else {
		hit, err = peripheral.Run(m, module, ports, semihost, *steps)
	}
	var warnings []string
	for _, irq := range meta.Interrupts {
		if irq.Vector < 0 || irq.Vector >= 256 || m.PriorityCheck[2*irq.Vector]&128 == 0 {
			continue
		}
		msg := fmt.Sprintf("%s: warning: interrupt vector %d (%s) entered at PC 0x%04X with priority %d, declared %d", irq.Location, irq.Vector, irq.Handler, irq.Address, m.PriorityCheck[2*irq.Vector+1], irq.Priority)
		if *asJSON && *console {
			warnings = append(warnings, msg)
		} else {
			fmt.Fprintln(diagnostics, msg)
		}
	}
	if err != nil {
		return fmt.Errorf("PC 0x%04X: %w", m.CPU.PC, err)
	}
	if outputErr != nil {
		return outputErr
	}
	finished := hit && slices.Contains(halts, m.CPU.PC)
	var entries []hot
	for pc, counter := range m.Profile {
		entries = append(entries, hot{pc, counter})
	}
	slices.SortFunc(entries, func(a, b hot) int { return cmp.Or(cmp.Compare(b.Cycles, a.Cycles), cmp.Compare(a.PC, b.PC)) })
	if *asJSON {
		canonical, err := image.Encode()
		if err != nil {
			return err
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(canonical))
		return json.NewEncoder(out).Encode(struct {
			Target, Unit                                      string
			ImageSHA256                                       string
			PC                                                uint16
			Breakpoint                                        bool
			Finished                                          bool `json:",omitempty"`
			Instructions, Cycles, Interrupts, InterruptCycles uint64
			PeakSP                                            byte
			Profile                                           []hot
			Warnings                                          []string `json:",omitempty"`
		}{dev.Name, dev.Unit, digest, m.CPU.PC, hit && !finished, finished, m.Instructions, m.CPU.Cycles, m.Interrupts, m.InterruptCycles, m.PeakSP, entries, warnings})
	}
	reason := "step limit"
	if finished {
		reason = "Program finished"
	} else if hit {
		reason = "breakpoint"
	}
	fmt.Fprintf(out, "PC 0x%04X (%s) · %d instructions · %d %s · peak SP 0x%02X\n", m.CPU.PC, reason, m.Instructions, m.CPU.Cycles, dev.Unit, m.PeakSP)
	fmt.Fprintf(out, "%d interrupts · %d entry cycles\n\nPC             Hits       Cycles   Successors (hits)\n", m.Interrupts, m.InterruptCycles)
	for i, h := range entries {
		if *top != 0 && i >= *top {
			break
		}
		fmt.Fprintf(out, "0x%04X %12d %12d ", h.PC, h.Hits, h.Cycles)
		var next []uint16
		for pc := range h.Next {
			next = append(next, pc)
		}
		slices.Sort(next)
		for _, pc := range next {
			fmt.Fprintf(out, "  0x%04X (%d)", pc, h.Next[pc])
		}
		fmt.Fprintln(out)
	}
	return nil
}
