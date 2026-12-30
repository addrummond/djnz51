package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/c2wire"
	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/mcs51"
)

func TestC2DStdout(t *testing.T) {
	dir := t.TempDir()
	src, hex := filepath.Join(dir, "test.c"), filepath.Join(dir, "test.hex")
	const firmware = `
#include <device.h>
#include <stdio.h>
#ifndef __DJNZ51_C2D
#error missing C2D provider
#endif
int main(void) {
    XBR2=0x80;
    SFRPAGE=15;
    if(putchar(0x1a5)!=0xa5) putchar('?');
    printf("%s", "Z");
    puts("");
    fflush(stdout);
    return 0;
}`
	if err := os.WriteFile(src, []byte(firmware), 0600); err != nil {
		t.Fatal(err)
	}
	build := func(flags ...string) error { return run(append(flags, "-o", hex, src)) }
	for _, flags := range [][]string{{"-target", "classic", "-stdout=c2d"}, {"-target", "efm8sb1", "-stdout=c2d", "-semihosting"}, {"-target", "efm8sb1", "-stdout=c2d", "-semihosting-buffer=5"}, {"-target", "efm8sb1", "-stdout=unknown"}} {
		if build(flags...) == nil {
			t.Fatal("accepted", flags)
		}
	}
	for _, args := range [][]string{{"-stdout=c2d"}, {"-transport", "spi-gpio", "-stdout=c2d", "-baud=9600"}, {"-transport", "uart-gpio", "-stdout=c2d", "-stdin"}} {
		if runHardware("console", args, io.Discard, io.Discard) == nil {
			t.Fatal("accepted", args)
		}
	}
	if build("-target", "efm8sb1", "-stdout=c2d", "-transport", "usb") == nil {
		t.Fatal("accepted USB timing")
	}
	if err := build("-target", "efm8sb1", "-stdout=c2d"); err != nil {
		t.Fatal(err)
	}
	slow := checkC2DOutput(t, hex)
	for _, transport := range []string{"pico", "spi-gpio", "uart-gpio"} {
		if err := build("-target", "efm8sb1", "-stdout=c2d", "-transport", transport); err != nil {
			t.Fatal(err)
		}
		cycles := checkC2DOutput(t, hex)
		if transport == "pico" {
			if cycles*10 >= slow {
				t.Fatalf("Pico took %d clocks, default %d", cycles, slow)
			}
		} else if cycles != slow {
			t.Fatalf("%s differs from default", transport)
		}
	}
}

func checkC2DOutput(t *testing.T, hex string) uint64 {
	t.Helper()
	read := func(path string) []byte {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var m mcs51.Map
	if err := json.Unmarshal(read(hex+".map"), &m); err != nil {
		t.Fatal(err)
	}
	if m.Semihosting != nil {
		t.Fatal("unexpected mailbox")
	}
	img, err := ihex.Parse(read(hex))
	if err != nil {
		t.Fatal(err)
	}
	c := emu.CPU{Target: m.Target}
	for a, b := range img {
		c.Code[a] = b
	}
	c.Reset()
	var edges []uint64
	prev := c.Direct(0xa0) & 128
	for int(c.PC) != m.Code["@halt"] {
		if c.Cycles > 1000000 {
			t.Fatal("timeout")
		}
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
		if level := c.Direct(0xa0) & 128; level != prev {
			edges = append(edges, c.Cycles)
			prev = level
		}
	}
	if c.Direct(0xa7) != 15 || prev != 128 {
		t.Fatal("page or idle level changed")
	}
	c.SetDirect(0xa7, 0)
	if c.Direct(0xe3) != 0xc0 || c.Direct(0xa6)&128 != 0 {
		t.Fatal("crossbar or pin mode")
	}
	if len(edges) != 60 {
		t.Fatalf("got %d edges", len(edges))
	}
	var decoder c2wire.C2DDecoder
	var got []byte
	for i, at := range edges {
		if b, ok := decoder.Edge(at, i%2 == 1, uint32(i+1)); ok {
			got = append(got, b)
		}
	}
	if !bytes.Equal(got, []byte{0xa5, 'Z', '\n'}) {
		t.Fatalf("decoded %x", got)
	}
	return c.Cycles
}
