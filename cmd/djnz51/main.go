// Command djnz51 compiles, simulates and benchmarks 8051 firmware.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/addrummond/djnz51/internal/clang"
	"github.com/addrummond/djnz51/internal/listing"
	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/peripheral"
	"github.com/addrummond/djnz51/internal/target"
)

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "c2":
			return runC2(args[1:], os.Stdout, os.Stderr)
		case "sim":
			return runSim(args[1:], os.Stdout)
		case "bench":
			return runBench(args[1:])
		}
	}
	return compile(args)
}

func compile(args []string) error {
	fs := flag.NewFlagSet("djnz51", flag.ContinueOnError)
	name := fs.String("target", "", "required device name (see -list-targets)")
	list := fs.Bool("list-targets", false, "list supported devices and exit")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: djnz51 -target name [options] -o output.hex input.c ...")
		fmt.Fprintln(fs.Output(), "       djnz51 -target name -measure-only [options] [-o prefix] input.c ...")
		fmt.Fprintln(fs.Output(), "       djnz51 -target name [-clang | -clang-analyze] [-clang-db dir] [-I dir] [-D name=value] input.c ...")
		fmt.Fprintln(fs.Output(), "       djnz51 sim -target name [options] firmware.hex")
		fmt.Fprintln(fs.Output(), "       djnz51 bench <command> [options]")
		fmt.Fprintln(fs.Output(), "       djnz51 c2 <probe|debug|flash|verify|console> [options]")
		fmt.Fprintln(fs.Output(), "\nUse djnz51 c2 -h, djnz51 sim -h or djnz51 bench -h for command help.\n\nCompiler options:")
		fs.PrintDefaults()
	}
	check := fs.Bool("clang", false, "check each source with Clang instead of building firmware")
	analyze := fs.Bool("clang-analyze", false, "run the Clang Static Analyzer instead of building firmware")
	db := fs.String("clang-db", "", "write compile_commands.json and analysis headers in this directory")
	var extra []string
	fs.Func("clang-arg", "append a Clang argument (repeatable)", func(v string) error { extra = append(extra, v); return nil })
	path := fs.String("o", "", "output .hex path or -measure-only report prefix")
	measure := fs.Bool("measure-only", false, "report flash usage even for oversized programs, without writing HEX")
	pluginPath := fs.String("sim-plugin", "", "embed a peripheral WASM module with -html")
	pretty := fs.Bool("html", false, "write an interactive source and assembly listing beside the HEX file")
	trial := fs.Bool("trial", false, "use Keil trial comparison origin 0x0800")
	stdout := fs.String("stdout", "", "stdout provider: c2d (blocking SB1 GPIO) or semihosting")
	transport := fs.String("transport", "", "-stdout=c2d timing: pico (fast), spi-gpio or uart-gpio (default timing)")
	semihost := fs.Bool("semihosting", false, "buffer stdout for an EFM8 C2 breakpoint")
	capacity := fs.Int("semihosting-buffer", 32, "semihosted stdout capacity in bytes (1..127)")
	fastSwitch := fs.Bool("fast-switch", false, "unroll thread stack and frame transfers at the cost of flash")
	threads := fs.Int("threads", 0, "thread slots including main (0 disables threads)")
	recursionStack := fs.Int("recursion-stack", 0, "XDATA bytes per recursive execution context (0 uses bounded frames)")
	speed := fs.Int("speed", 3, "maximum hot function level (0 disables speed hints, 1–3 cap them)")
	profilePath := fs.String("profile", "", "weight hot functions using djnz51 sim -json from a -speed=0 build")
	interrupts := map[int]string{}
	priorities := map[int]int{}
	fs.Func("irq", "bind a classic interrupt (number[:priority]=handler)", func(s string) error {
		number, handler, ok := strings.Cut(s, "=")
		number, priority, explicit := strings.Cut(number, ":")
		v, err := strconv.Atoi(number)
		if explicit {
			level, e := strconv.Atoi(priority)
			if e != nil || level < 0 {
				return fmt.Errorf("expected a nonnegative interrupt priority")
			}
			if level != 0 {
				priorities[v] = level
			}
		}
		if !ok || handler == "" || err != nil || v < 0 || v > 4 {
			return fmt.Errorf("expected vector 0..4 and handler, e.g. 1=timer")
		}
		if _, exists := interrupts[v]; exists {
			return fmt.Errorf("duplicate interrupt vector %d", v)
		}
		interrupts[v] = handler
		return nil
	})
	var includes, defines []string
	fs.Func("I", "add a header search directory", func(v string) error { includes = append(includes, v); return nil })
	fs.Func("D", "define NAME or NAME=value", func(v string) error { defines = append(defines, v); return nil })
	var flags []string
	for j := 0; j < len(args); j++ {
		v := args[j]
		if v == "--" || !strings.HasPrefix(v, "-") {
			flags = append(flags, args[j:]...)
			break
		}
		if len(v) > 2 && (v[:2] == "-D" || v[:2] == "-I") && v[2] != '=' {
			v = v[:2] + "=" + v[2:]
		}
		flags = append(flags, v)
		if (v == "-D" || v == "-I" || v == "-o" || v == "-irq" || v == "-speed" || v == "-profile" || v == "-target" || v == "-sim-plugin" || v == "-clang-db" || v == "-clang-arg") && j+1 < len(args) {
			j++
			flags = append(flags, args[j])
		}
	}
	if err := fs.Parse(flags); err != nil {
		return err
	}
	if *list {
		target.List(os.Stdout)
		return nil
	}
	dev, err := target.Parse(*name)
	if err != nil {
		return err
	}
	c2d := mcs51.C2DOff
	if *transport != "" && *stdout != "c2d" {
		return fmt.Errorf("compiler -transport requires -stdout=c2d")
	}
	switch *stdout {
	case "":
	case "semihosting":
		*semihost = true
	case "c2d":
		switch *transport {
		case "", "spi-gpio", "uart-gpio":
			c2d = mcs51.C2DGPIO
		case "pico":
			c2d = mcs51.C2DPico
		default:
			return fmt.Errorf("unknown C2D transport %q (choose pico, spi-gpio or uart-gpio)", *transport)
		}
		if *semihost || !dev.EFM8SB1() {
			return fmt.Errorf("-stdout=c2d requires EFM8SB1 without -semihosting")
		}
	default:
		return fmt.Errorf("unknown -stdout %q (choose c2d or semihosting)", *stdout)
	}
	if *semihost {
		if !dev.CIP51() || !strings.HasPrefix(dev.Name, "efm8") {
			return fmt.Errorf("-semihosting requires an EFM8 target")
		}
		if *capacity < 1 || *capacity > 127 {
			return fmt.Errorf("-semihosting-buffer requires 1..127 bytes")
		}
	} else {
		supplied := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "semihosting-buffer" {
				supplied = true
			}
		})
		if supplied {
			return fmt.Errorf("-semihosting-buffer requires -semihosting")
		}
		*capacity = 0
	}
	if *measure && (*pretty || *check || *analyze || *db != "") {
		return fmt.Errorf("-measure-only cannot be combined with -html or Clang analysis")
	}
	if *check && *analyze {
		return fmt.Errorf("choose either -clang or -clang-analyze")
	}
	if *check || *analyze || *db != "" {
		if fs.NArg() == 0 || *path != "" || *pretty || *trial || *profilePath != "" {
			return fmt.Errorf("Clang analysis requires input files and cannot be combined with -o, -html, -trial or -profile")
		}
		if *semihost {
			defines = append(defines, "__DJNZ51_SEMIHOSTING=1")
		}
		if c2d != mcs51.C2DOff {
			defines = append(defines, "__DJNZ51_C2D=1")
		}
		if *threads > 0 {
			defines = append(defines, fmt.Sprintf("__DJNZ51_THREADS=%d", *threads))
		}
		return clang.Run(fs.Args(), clang.Options{
			Target: dev, Includes: includes, Defines: defines, Extra: extra,
			Database: *db, Check: *check, Analyze: *analyze,
		})
	}
	if len(extra) != 0 {
		return fmt.Errorf("-clang-arg requires -clang, -clang-analyze or -clang-db")
	}
	hex := strings.EqualFold(filepath.Ext(*path), ".hex")
	if *measure {
		if fs.NArg() == 0 || hex {
			return fmt.Errorf("usage: djnz51 -target name -measure-only [-o report-prefix] input.c ... (omit the .hex extension)")
		}
	} else if fs.NArg() == 0 || !hex {
		return fmt.Errorf("usage: djnz51 -target name [-html] [-trial] [-speed 0..3] [-profile file] [-irq number[:priority]=handler] [-I dir] [-D name=value] -o output.hex input.c ...")
	}
	if *speed < 0 || *speed > 3 {
		return fmt.Errorf("-speed requires a level from 0 to 3")
	}
	var profile *mcs51.SpeedProfile
	if *profilePath != "" {
		data, err := os.ReadFile(*profilePath)
		if err != nil {
			return err
		}
		profile = new(mcs51.SpeedProfile)
		if err = json.Unmarshal(data, profile); err != nil {
			return fmt.Errorf("speed profile: %w", err)
		}
	}
	suffixes := []string{"", ".map", ".lst"}
	build := mcs51.CompileFilesWithOptions
	if *measure {
		build = mcs51.MeasureFilesWithOptions
		suffixes = []string{".map", ".lst"}
		if *path == "" {
			suffixes = nil
		}
	}
	var plugin []byte
	if *pluginPath != "" {
		if !*pretty {
			return fmt.Errorf("-sim-plugin requires -html")
		}
		plugin, err = os.ReadFile(*pluginPath)
		if err != nil {
			return err
		}
		if err := peripheral.Validate(plugin); err != nil {
			return err
		}
	}
	var source *mcs51.SourceListing
	if *pretty {
		source = new(mcs51.SourceListing)
		suffixes = append(suffixes, ".html")
	}
	var inputs []os.FileInfo
	paths := fs.Args()
	if *pluginPath != "" {
		paths = append(append([]string{}, paths...), *pluginPath)
	}
	if *profilePath != "" {
		paths = append(append([]string{}, paths...), *profilePath)
	}
	for _, input := range paths {
		info, err := os.Stat(input)
		if err != nil {
			return err
		}
		inputs = append(inputs, info)
	}
	for _, suffix := range suffixes {
		item := *path + suffix
		if st, e := os.Lstat(item); e == nil {
			for _, info := range inputs {
				if !st.Mode().IsRegular() || os.SameFile(info, st) {
					return fmt.Errorf("refusing to overwrite %s", item)
				}
			}
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	for _, suffix := range suffixes {
		if e := os.Remove(*path + suffix); e != nil && !os.IsNotExist(e) {
			return e
		}
	}
	var stats *mcs51.BuildStats
	if os.Getenv("DJNZ51_STATS") == "1" {
		stats = mcs51.NewBuildStats()
		defer stats.Write(os.Stderr)
	}
	out, err := build(fs.Args(), includes, defines, mcs51.Options{C2D: c2d, Semihosting: *capacity, Threads: *threads, FastSwitch: *fastSwitch, RecursionStack: *recursionStack, Stats: stats, Target: dev, SpeedLimit: speed, Profile: profile, Listing: source, Trial: *trial, Interrupts: interrupts, IRQPriorities: priorities})
	if err != nil {
		return err
	}
	for _, w := range out.Warnings {
		fmt.Fprintln(os.Stderr, w)
	}
	if *measure {
		fmt.Println(flashReport(out))
		if *path == "" {
			return nil
		}
		return out.WriteReport(*path)
	}
	if source != nil {
		if err := listing.Write(*path+".html", out, source, plugin); err != nil {
			return err
		}
	}
	return out.Write(*path)
}

func flashReport(out mcs51.Output) string {
	dev := out.Map.Device()
	span := 0
	for addr := range out.Image {
		span = max(span, int(addr)+1)
	}
	report := fmt.Sprintf("%s: %d programmed bytes, flash span %d/%d bytes", dev.Name, len(out.Image), span, dev.FlashBytes)
	if excess := span - dev.FlashBytes; excess > 0 {
		report += fmt.Sprintf(" (%d bytes over)", excess)
	}
	if err := out.CheckFlash(); err != nil {
		report += fmt.Sprintf("\nNot deployable: %v", err)
	}
	return report
}

func main() {
	if err := run(os.Args[1:]); err != nil && err != flag.ErrHelp {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
