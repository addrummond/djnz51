package sim

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
)

// Hand-encoded 8051 smoke image. It processes benchmark commands and writes
// sample XOR 0x5a for sample commands. All addresses and operands below are hex.
//
//	0000 LJMP 0003          000e SJMP 0020
//	0003 MOV SP,#2f         0010 CJNE A,#02,0018
//	0006 MOV 20,#00         0013 MOV 22,#00
//	0009 MOV A,20 (ready)   0016 SJMP 0009
//	000b CJNE A,#03,0010    0018 MOV A,21
//	                        001a XRL A,#5a
//	                        001c MOV 22,A
//	                        001e SJMP 0009
//	                        0020 SJMP 0020 (done)
//
//go:embed smoke.hex
var smokeImage string

var smokeMailbox = Mailbox{Ready: 9, Done: 0x20, Command: 0x20, Sample: 0x21, Response: 0x22}

// SmokeImage returns a copy of the hand-encoded Intel HEX.
func SmokeImage() []byte {
	return []byte(smokeImage)
}

// Smoke runs the hand-encoded image twice and checks its observable outputs.
func Smoke() error {
	dir, err := os.MkdirTemp("", "djnz51-sim-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "smoke.hex")
	if err := os.WriteFile(path, SmokeImage(), 0o600); err != nil {
		return err
	}
	commands := []Command{{Sample, 0x37}, {Reset, 0}, {Sample, 0xa5}, {Finish, 0}}
	want := []byte{0x6d, 0, 0xff}
	for run := 1; run <= 2; run++ {
		got, err := Run(path, smokeMailbox, commands)
		if err != nil {
			return fmt.Errorf("smoke run %d: %w", run, err)
		}
		if !bytes.Equal(got, want) {
			return fmt.Errorf("smoke run %d: got %x, want %x", run, got, want)
		}
	}
	return nil
}
