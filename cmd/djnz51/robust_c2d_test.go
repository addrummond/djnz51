package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/c2wire"
	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/target"
)

// Keep IDs and inputs in the same image. One upload exercises both
// carry propagation and a variable shift across byte boundaries.
const batchSource = `
#include <board/system.h>
#include <stdio.h>
volatile unsigned char inputs[]={0,1,127,128,254,255};
void main(void){
 watchdog_disable();
 for(unsigned char i=0;i<6;i++){
 unsigned x=inputs[i]*257u;
 unsigned y=(x+513u)^(x>>(i+1));
 putchar(0xa5);putchar(i);putchar(y&255);putchar(y>>8);
 }
 putchar(0x5a);
}`

func checkFrames(data []byte) error {
	if len(data) == 0 {
		return errors.New("capture timeout")
	}
	for id, v := range []uint16{0, 1, 127, 128, 254, 255} {
		if len(data) < 4 {
			return fmt.Errorf("truncated case %d", id)
		}
		if data[0] != 0xa5 || data[1] != byte(id) {
			return fmt.Errorf("expected frame %d, got %x", id, data[:2])
		}
		x := v * 257
		want := (x + 513) ^ (x >> (id + 1))
		for field, b := range []byte{byte(want), byte(want >> 8)} {
			if data[2+field] != b {
				return fmt.Errorf("case %d byte %d: got %02x want %02x", id, field, data[2+field], b)
			}
		}
		data = data[4:]
	}
	if !bytes.Equal(data, []byte{0x5a}) {
		return errors.New("missing or extra completion data")
	}
	return nil
}

func prepareBatch(t *testing.T, dir string) (string, []byte) {
	t.Helper()
	src, hex := filepath.Join(dir, "batch.c"), filepath.Join(dir, "batch.hex")
	if err := os.WriteFile(src, []byte(batchSource), 0600); err != nil {
		t.Fatal(err)
	}
	dev, err := target.Parse("efm8sb10f8g")
	if err != nil {
		t.Fatal(err)
	}
	out, err := mcs51.CompileFilesWithOptions([]string{src}, nil, nil, mcs51.Options{Target: dev, C2D: mcs51.C2DPico})
	if err != nil {
		t.Fatal(err)
	}
	if err = out.Write(hex); err != nil {
		t.Fatal(err)
	}
	pages := map[uint32]bool{}
	c := emu.CPU{Target: dev}
	for a, v := range out.Image {
		if a >= 1024 {
			t.Fatal("batch exceeds two-page limit")
		}
		c.Code[a] = v
		pages[a/512] = true
	}
	mask := ihex.Image{}
	for page := range pages {
		for i := range uint32(512) {
			mask[page*512+i] = 255
		}
	}
	encoded, err := mask.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(hex+".pages", encoded, 0600); err != nil {
		t.Fatal(err)
	}
	c.Reset()
	level := c.Direct(0xa0) & 128
	var decoder c2wire.C2DDecoder
	var data []byte
	var edges uint32
	for steps := 0; int(c.PC) != out.Map.Code["@halt"]; steps++ {
		if steps >= 2000000 {
			t.Fatal("timeout waiting for completion")
		}
		if err = c.Step(); err != nil {
			t.Fatal(err)
		}
		if v := c.Direct(0xa0) & 128; v != level {
			edges++
			level = v
			if b, ok := decoder.Edge(c.Cycles, v != 0, edges); ok {
				data = append(data, b)
			}
		}
	}
	if err = checkFrames(data); err != nil {
		t.Fatalf("%v: %x", err, data)
	}
	return hex, data
}

// A verify mismatch still saves the full requested ranges. Check the
// backup shape and verify it independently before the first erase.
type benchCommand func(op string, args []string, out io.Writer) error

func benchBatch(run benchCommand, hex, port, backup string, expected []byte) (err error) {
	if port == "" || backup == "" || !filepath.IsAbs(backup) {
		return errors.New("select a dedicated probe and absolute backup path")
	}
	flags := []string{"-transport=pico", "-pico=" + port, "-target=efm8sb10f8g"}
	if err = run("verify", append(flags, "-o", backup, hex+".pages"), io.Discard); err != nil {
		// A restart, transport or write error joined to a mismatch must
		// abort before programming, even if the backup file exists.
		if strings.Contains(err.Error(), "\n") || !strings.Contains(err.Error(), "bytes differ, first at") {
			return err
		}
	}
	read := func(path string) (ihex.Image, error) {
		b, e := os.ReadFile(path)
		if e != nil {
			return nil, e
		}
		return ihex.Parse(b)
	}
	pages, err := read(hex + ".pages")
	if err != nil {
		return err
	}
	saved, err := read(backup)
	if err != nil {
		return err
	}
	if len(pages) == 0 || len(saved) != len(pages) {
		return errors.New("incomplete backup")
	}
	for a := range pages {
		if _, ok := saved[a]; !ok {
			return fmt.Errorf("backup missing address %x", a)
		}
	}
	verify := func() error { return run("verify", append(flags, backup), io.Discard) }
	if err = verify(); err != nil {
		return err
	}
	defer func() {
		restore := run("flash", append(flags, backup), io.Discard)
		err = errors.Join(err, restore, verify())
	}()
	var data bytes.Buffer
	if err = run("flash", append(flags, "-stdout=c2d", "-duration=3s", hex), &data); err != nil {
		return err
	}
	if err = checkFrames(data.Bytes()); err != nil {
		return err
	}
	if !bytes.Equal(expected, data.Bytes()) {
		return errors.New("capture differs from simulator")
	}
	return nil
}

func TestRobustC2D(t *testing.T) {
	hex, want := prepareBatch(t, t.TempDir())
	for i := range len(want) {
		if checkFrames(want[:i]) == nil {
			t.Fatal("accepted truncation", i)
		}
		bad := bytes.Clone(want)
		bad[i] ^= 1
		if checkFrames(bad) == nil {
			t.Fatal("accepted corruption", i)
		}
	}
	if checkFrames(append(bytes.Clone(want[:4]), want...)) == nil {
		t.Fatal("duplicate frame")
	}
	for _, fault := range []string{"", "short", "restart", "verify", "capture", "program", "restore", "readback"} {
		backup := filepath.Join(t.TempDir(), "saved.hex")
		var ops []string
		run := func(op string, args []string, out io.Writer) error {
			ops = append(ops, op)
			switch len(ops) {
			case 1:
				data, err := os.ReadFile(hex + ".pages")
				if err != nil {
					return err
				}
				if fault == "short" {
					data = nil
				}
				if err = os.WriteFile(backup, data, 0600); err != nil {
					return err
				}
				mismatch := errors.New("1 of 512 bytes differ, first at 0")
				if fault == "restart" {
					return errors.Join(mismatch, errors.New("restart error"))
				}
				return mismatch
			case 2:
				if fault == "verify" {
					return errors.New("unstable")
				}
			case 3:
				if fault == "program" {
					return errors.New("upload failed")
				}
				if fault != "capture" {
					_, err := out.Write(want)
					return err
				}
			case 4:
				if args[len(args)-1] != backup {
					t.Fatal("wrong restore image")
				}
				if fault == "restore" {
					return errors.New("restore")
				}
			case 5:
				if fault == "readback" {
					return errors.New("readback")
				}
			}
			return nil
		}
		err := benchBatch(run, hex, "fake", backup, want)
		sequence := "verify verify flash flash verify"
		if fault == "short" || fault == "restart" {
			sequence = "verify"
		}
		if fault == "verify" {
			sequence = "verify verify"
		}
		if (err != nil) != (fault != "") || strings.Join(ops, " ") != sequence {
			t.Fatal(fault, err, ops)
		}
	}
}
