package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/addrummond/djnz51/internal/bench"
	"github.com/addrummond/djnz51/internal/sim"
)

const benchUsage = `Usage: djnz51 bench <command> [options]
  smoke                 Run the simulator self-test
  random [flags]        Check generated programs or compare sizes with -keil-size
  reference <workload>  Build a reference image
  compare <workload>    Compare with a reference image
  placement sampling    Compare memory placements
  release               Check benchmark references

Workloads: debounce, pixels, sampling, format, combined`

func runBench(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "-h", "--help":
			fmt.Fprintln(os.Stdout, benchUsage)
			return nil
		}
	}
	if len(args) > 0 && args[0] == "random" {
		fs := flag.NewFlagSet("djnz51 bench random", flag.ContinueOnError)
		family := fs.String("family", "arithmetic", "program family (arithmetic, alias, expression, mutation, pressure, promotion, signed, variadic or wide)")
		seed := fs.Uint64("seed", 1, "first program seed")
		count := fs.Int("count", 10, "number of consecutive seeds")
		sdcc := fs.Bool("sdcc", false, "also check SDCC")
		sizes := fs.Bool("keil-size", false, "compare with licensed Keil SPEED and SIZE builds, retaining larger djnz51 cases")
		keil := fs.Bool("keil", false, "also check your licensed Keil C51 installation (DJNZ51_KEIL_BIN, SPEED)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return fmt.Errorf("unexpected arguments: %v", fs.Args())
		}
		if err := bench.Random(*family, *seed, *count, *sdcc, *keil, *sizes); err != nil {
			return err
		}
		fmt.Printf("passed %d programs starting at seed %d\n", *count, *seed)
		return nil
	}
	if len(args) > 0 && args[0] == "release" {
		fs := flag.NewFlagSet("djnz51 bench release", flag.ContinueOnError)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return fmt.Errorf("unexpected arguments: %v", fs.Args())
		}
		return bench.Release()
	}
	if len(args) == 1 && args[0] == "smoke" {
		return sim.Smoke()
	}
	if len(args) == 2 {
		switch args[0] {
		case "compare":
			return bench.Compare(args[1])
		case "reference":
			return bench.Reference(args[1])
		case "placement":
			return bench.Placement(args[1])
		}
	}
	return fmt.Errorf("%s", benchUsage)
}
