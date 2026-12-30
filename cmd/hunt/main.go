// Command hunt executes one reproducible differential probe.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/addrummond/djnz51/internal/bench"
)

func main() {
	var h bench.Hunt
	flag.StringVar(&h.Family, "family", "cells", "kernel family")
	flag.Uint64Var(&h.Seed, "seed", 1, "base seed")
	flag.StringVar(&h.Target, "target", "efm8sb1", "chip profile")
	flag.StringVar(&h.Mode, "mode", "normal", "compiler configuration")
	flag.StringVar(&h.Dir, "dir", "", "new artifact directory")
	flag.StringVar(&h.Parent, "parent", "", "parent genes in hex")
	flag.Parse()
	if err := h.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
