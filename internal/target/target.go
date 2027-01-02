// Package target describes the devices supported by the compiler and debugger.
package target

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/device"
)

type Profile struct {
	Name, Core, Unit                  string
	FlashBytes, IRAMBytes, XDATABytes int
	Vectors                           string
	// Each address supplies one priority bit per classic source, low bit first.
	PriorityRegisters []int
}

// An unnamed profile uses the classic register layout in standalone
// simulator runs and target-independent compiler tests.
func (p Profile) PrioritySFRs() []int {
	if p.PriorityRegisters == nil {
		return []int{0xb8}
	}
	return p.PriorityRegisters
}
func (p Profile) PriorityLevels() int { return 1 << len(p.PrioritySFRs()) }

var profiles = []Profile{
	{"efm8bb31f64g", "CIP-51", "SYSCLKs", 0xfa00, 256, 4096, "0–19", []int{0xb8, 0xf2}},
	{"efm8sb10f8g", "CIP-51", "SYSCLKs", 8191, 256, 256, "0–12,14–17,19–21", []int{0xb8}},
	{"efm8sb10f8a", "CIP-51", "SYSCLKs", 8191, 256, 256, "0–12,14–17,19–21", []int{0xb8}},
	{"efm8sb10f4g", "CIP-51", "SYSCLKs", 4095, 256, 256, "0–12,14–17,19–21", []int{0xb8}},
	{"efm8sb10f2g", "CIP-51", "SYSCLKs", 2047, 256, 0, "0–12,14–17,19–21", []int{0xb8}},
	{"efm8lb12f64e", "CIP-51", "SYSCLKs", 0xfa00, 256, 4096, "0–19", []int{0xb8, 0xf2}},
	{"efm8lb12f32e", "CIP-51", "SYSCLKs", 32768, 256, 2048, "0–19", []int{0xb8, 0xf2}},
	{"efm8lb11f32e", "CIP-51", "SYSCLKs", 32768, 256, 2048, "0–19", []int{0xb8, 0xf2}},
	{"efm8lb11f16e", "CIP-51", "SYSCLKs", 16384, 256, 1024, "0–19", []int{0xb8, 0xf2}},
	{"efm8lb10f16e", "CIP-51", "SYSCLKs", 16384, 256, 1024, "0–19", []int{0xb8, 0xf2}},
	{"efm8ub10f16g", "CIP-51", "SYSCLKs", 16384, 256, 2048, "0–19", []int{0xb8, 0xf2}},
	{"efm8ub11f16g", "CIP-51", "SYSCLKs", 16384, 256, 2048, "0–19", []int{0xb8, 0xf2}},
	{"efm8ub10f8g", "CIP-51", "SYSCLKs", 8192, 256, 2048, "0–19", []int{0xb8, 0xf2}},
	{"efm8ub20f32g", "CIP-51", "SYSCLKs", 32767, 256, 2048, "0–16,18–20", []int{0xb8}},
	{"classic", "8051", "machine cycles", 8191, 256, 256, "0–4", []int{0xb8}},
}

func Parse(name string) (Profile, error) {
	if name == "" {
		return Profile{}, fmt.Errorf("-target is required (see -list-targets)")
	}
	switch strings.ToLower(name) {
	case "efm8bb3":
		name = "efm8bb31f64g"
	case "efm8lb1":
		name = "efm8lb12f64e"
	case "efm8ub2":
		name = "efm8ub20f32g"
	case "efm8ub1":
		name = "efm8ub10f16g"
	case "efm8sb1":
		name = "efm8sb10f8g"
	}
	for _, p := range profiles {
		if strings.EqualFold(name, p.Name) {
			p.PriorityRegisters = slices.Clone(p.PriorityRegisters)
			return p, nil
		}
	}
	return Profile{}, fmt.Errorf("unknown target %q (see -list-targets)", name)
}

func List(w io.Writer) {
	fmt.Fprintln(w, "Target       Core     Usable CODE  IRAM  XDATA  Priorities  Interrupt vectors")
	for _, p := range profiles {
		fmt.Fprintf(w, "%-12s %-8s %11d %5d %6d  %10d  %s\n", p.Name, p.Core, p.FlashBytes, p.IRAMBytes, p.XDATABytes, p.PriorityLevels(), p.Vectors)
	}
	fmt.Fprintln(w, "Aliases: efm8bb3 = efm8bb31f64g, efm8sb1 = efm8sb10f8g, efm8lb1 = efm8lb12f64e, efm8ub1 = efm8ub10f16g, efm8ub2 = efm8ub20f32g. classic is a timing comparison profile.")
}

func (p Profile) SupportsC2Debug() bool { return p.EFM8SB1() || p.Name == "efm8bb31f64g" }
func (p Profile) EFM8SB1() bool         { return strings.HasPrefix(p.Name, "efm8sb1") }
func (p Profile) CIP51() bool           { return p.Core == "CIP-51" }

func (p Profile) PagedFamily() *device.Family {
	switch {
	case strings.HasPrefix(p.Name, "efm8ub2"):
		return device.UB2
	case p.Name == "efm8bb31f64g", strings.HasPrefix(p.Name, "efm8lb1"):
		return device.LB1
	case strings.HasPrefix(p.Name, "efm8ub1"):
		return device.UB1
	}
	return nil
}
func (p Profile) Registers() []device.Register {
	if p.Name == "efm8bb31f64g" {
		return device.BB3Registers()
	}
	if f := p.PagedFamily(); f != nil {
		return f.Registers
	}
	if p.EFM8SB1() {
		return device.Registers
	}
	return nil
}

// USB FIFO memory is not available for ordinary C objects on UB1.
func (p Profile) AllocatableXDATA() int {
	if strings.HasPrefix(p.Name, "efm8ub1") {
		return 1024
	}
	return p.XDATABytes
}

// SupportsVector describes the vectors available to firmware handlers.
// Compiler-managed handlers are restricted to the five classic sources.
func (p Profile) SupportsVector(v int) bool {
	if v >= 0 && v <= 4 {
		return true
	}
	vectors := device.Vectors
	if f := p.PagedFamily(); f != nil {
		vectors = f.Vectors
	}
	if p.CIP51() {
		for _, vec := range vectors {
			if vec.Number == v {
				return true
			}
		}
	}
	return false
}

// FarPointers gives CODE an independent tag when a bit of the address
// can no longer distinguish flash from XDATA.
func (p Profile) FarPointers() bool { return p.FlashBytes > 0x8000 }

func (p Profile) Defines() []string {
	if !p.EFM8SB1() && p.PagedFamily() == nil {
		return nil
	}
	defs := []string{"__" + strings.ToUpper(p.Name[:7]) + "__=1", "__CIP51__=1", "__" + strings.ToUpper(p.Name) + "__=1"}
	if p.FarPointers() {
		defs = append(defs, "__DJNZ51_FAR_POINTERS__=1")
	}
	return defs
}

// SourceOptions are the build switches that affect predefined macros.
type SourceOptions struct {
	Threads          int
	C2D, Semihosting bool
}

// Predefines preserves driver order. User -D options follow device defaults,
// then the compiler selects the requested runtime providers.
func (p Profile) Predefines(user []string, opts SourceOptions) []string {
	defs := append(p.Defines(), user...)
	if opts.C2D {
		defs = append(defs, "__DJNZ51_C2D=1")
	}
	if opts.Semihosting {
		defs = append(defs, "__DJNZ51_SEMIHOSTING=1")
	}
	if opts.Threads != 0 {
		defs = append(defs, fmt.Sprintf("__DJNZ51_THREADS=%d", opts.Threads))
	}
	return defs
}
