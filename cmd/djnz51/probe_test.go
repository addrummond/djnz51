package main

import (
	"bytes"
	"flag"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestConsoleDuplex(t *testing.T) {
	port, target := net.Pipe()
	defer port.Close()
	defer target.Close()
	if err := target.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	captured := make(chan error, 1)
	go func() { _, err := io.Copy(&out, port); captured <- err }()
	tx := make([]byte, 256)
	for i := range tx {
		tx[i] = byte(i)
	}
	done := make(chan error, 1)
	go func() { done <- stream(port, bytes.NewReader(tx), captured, 2*time.Second) }()
	if _, err := target.Write([]byte("start\r\n")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(tx))
	if _, err := io.ReadFull(target, got); err != nil || !bytes.Equal(got, tx) {
		t.Fatal(got, err)
	}
	if _, err := target.Write([]byte("ack\x00")); err != nil {
		t.Fatal(err)
	}
	target.Close()
	if err := <-done; err != nil || out.String() != "start\r\nack\x00" {
		t.Fatal(err, out.String())
	}
}

func TestC2Commands(t *testing.T) {
	for _, path := range []string{"", "probe", "probe list", "probe info", "probe dbgmode", "probe power", "probe reset", "probe vcom", "probe target", "reset", "flash", "verify", "console"} {
		var log bytes.Buffer
		err := runC2(append(strings.Fields(path), "-h"), io.Discard, &log)
		if err != flag.ErrHelp || !strings.Contains(log.String(), "c2") {
			t.Fatalf("%q: %v %s", path, err, log.String())
		}
	}
	for _, line := range []string{"probe dbgmode OUT MCU", "probe dbgmode IN", "probe dbgmode -sn 123 invalid", "probe power toggle", "probe power on off", "probe reset all", "probe vcom -port 34902", "console -baud 0", "console -port x -sn 1", "flash -backend native", "flash -dry-run -stdin -console", "flash -stdin", "verify", "send"} {
		if err := runC2(strings.Fields(line), io.Discard, io.Discard); err == nil {
			t.Errorf("accepted %q", line)
		}
	}
}

func TestDirectTransportOptions(t *testing.T) {
	for _, tc := range []struct{ line, want string }{
		{"reset", "target reset requires"},
		{"reset -transport usb", "target reset requires"},
		{"reset -transport pico", "-pico DEVICE"},
		{"reset -transport spi-gpio -c2d -1", "nonnegative"},
		{"reset -transport spi-gpio extra", "unexpected arguments"},
		{"reset -transport uart-gpio -pico x", "requires -transport pico"},
		{"console -transport uart-gpio -stdin", "receive-only"},
		{"console -transport uart-gpio -port /dev/serial0", "-uart"},
		{"probe target -transport uart-gpio -sn 123", "-sn"},
		{"probe target -transport uart-gpio -select-c2", "-select-c2"},
		{"probe target -transport uart-gpio -c2d -1", "nonnegative"},
		{"probe target -transport spi-gpio -sn 123", "-sn"},
		{"console -transport spi-gpio -port /dev/serial0", "-uart"},
		{"probe target -transport pico", "-pico DEVICE"},
		{"probe target -pico x", "requires -transport pico"},
		{"probe target -transport pico -pico x -sn 12", "-sn"},
		{"console -transport pico -pico x -stdin -baud 300", "1200"},
		{"console -transport pico -pico x -baud 300", "1200"},
		{"console -transport pico -port x", "-pico DEVICE"},
		{"probe target -transport other", "unknown C2 transport"},
		{"probe target -c2d 3", "require -transport"},
	} {
		if err := runC2(strings.Fields(tc.line), io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.line, err)
		}
	}
}

func TestSPITransport(t *testing.T) {
	var o c2Options
	fs := flag.NewFlagSet("spi", flag.ContinueOnError)
	o.flags(fs)
	if err := fs.Parse(strings.Fields("-transport spi-gpio -uart /dev/ttyAMA0")); err != nil {
		t.Fatal(err)
	}
	d, err := o.device("")
	if err != nil || d.Direct == nil || !d.Direct.SPI || d.Direct.Line != 27 || d.Port != "/dev/ttyAMA0" {
		t.Fatalf("device %+v, error %v", d, err)
	}
}

func TestDebugModeCommander(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as Commander")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "commander"), []byte("#!/bin/sh\necho \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for mode, want := range map[string]string{
		"":    "adapter dbgmode -s 000123",
		"OUT": "adapter dbgmode OUT -s 000123",
		"MCU": "adapter dbgmode MCU -s 000123",
	} {
		var out bytes.Buffer
		if err := runDebugMode("000123", mode, &out, io.Discard); err != nil || strings.TrimSpace(out.String()) != want {
			t.Fatalf("mode %q: %v, got %q", mode, err, out.String())
		}
	}
}
