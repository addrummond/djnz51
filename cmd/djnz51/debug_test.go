package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/probe"
)

func TestDebugFlags(t *testing.T) {
	for _, args := range []string{"-break 0xfa00", "-break 3 -break 0x03", "-break 1 -break 2 -break 3 -break 4 -break 5", "-break 1 -timeout 0", "-iram 0:0", "-xram 4095:2", "-iram 255:2", "-iram 4", "-steps -1"} {
		// Invalid requests must fail before device selection.
		err := runDebug(append([]string{"-transport", "invalid"}, strings.Fields(args)...), io.Discard, io.Discard)
		if err == nil || strings.Contains(err.Error(), "unknown C2 transport") {
			t.Errorf("%s: %v", args, err)
		}
	}
	var o probe.DebugOptions
	if err := debugRange(&o.IRAM)("0x80:017"); err != nil || o.IRAM.Start != 128 || o.IRAM.Count != 17 {
		t.Fatal(o, err)
	}
	var buf bytes.Buffer
	r := probe.DebugResult{PCs: []uint16{0xabcd}, Registers: &probe.CPURegisters{PSW: 16}, IRAM: make([]byte, 17)}
	if err := printDebug(&buf, o, r); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"0\tPC=0xABCD", "Bank 2", "IRAM 80:", "IRAM 90: 00\n"} {
		if !strings.Contains(buf.String(), s) {
			t.Fatal(buf.String())
		}
	}
}
