//go:build robustpico

package main

import (
	"flag"
	"io"
	"os"
	"testing"
)

var (
	dedicatedPort = flag.String("bench-pico", "", "dedicated Pico 2 serial device")
	backupPath    = flag.String("bench-backup", "", "new persistent absolute HEX path")
	approved      = flag.Bool("bench-program", false, "authorize resetting and temporarily programming a dedicated SB1")
)

func TestDedicatedPicoBatch(t *testing.T) {
	if !*approved {
		t.Skip("requires explicit bench authorization")
	}
	hex, want := prepareBatch(t, t.TempDir())
	run := func(op string, args []string, out io.Writer) error {
		if op == "verify" {
			return runVerify(args, out, os.Stderr)
		}
		return runHardware(op, args, out, os.Stderr)
	}
	if err := benchBatch(run, hex, *dedicatedPort, *backupPath, want); err != nil {
		t.Fatal(err)
	}
}
