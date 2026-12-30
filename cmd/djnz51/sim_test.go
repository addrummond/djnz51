package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/peripheral/testdata"
)

func TestRunSim(t *testing.T) {
	const path = "../../internal/sim/smoke.hex"
	var b bytes.Buffer
	if err := runSim([]string{"-target", "classic", "-break", "0x09", path}, &b); err != nil || !strings.Contains(b.String(), "PC 0x0009 (breakpoint) · 3 instructions") {
		t.Fatal(err, b.String())
	}
	b.Reset()
	if err := runSim([]string{"-target", "classic", "-steps", "1", "-json", path}, &b); err != nil || !strings.Contains(b.String(), `"Next":{"3":1}`) {
		t.Fatal(err, b.String())
	}
}

func TestSimTarget(t *testing.T) {
	const path = "../../internal/sim/smoke.hex"
	var b bytes.Buffer
	if err := runSim([]string{path}, &b); err == nil || !strings.Contains(err.Error(), "-target") {
		t.Fatal(err)
	}
	if err := runSim([]string{"-list-targets"}, &b); err != nil || !strings.Contains(b.String(), "efm8sb10f2g") {
		t.Fatal(err, b.String())
	}
	b.Reset()
	if err := runSim([]string{"-target=efm8sb1", "-steps=1", "-json", path}, &b); err != nil || !strings.Contains(b.String(), `"Cycles":4`) || !strings.Contains(b.String(), `"Target":"efm8sb10f8g"`) {
		t.Fatal(err, b.String())
	}
}

func TestSimConsole(t *testing.T) {
	dir := t.TempDir()
	src, hex := filepath.Join(dir, "console.c"), filepath.Join(dir, "console.hex")
	const code = `#include <device.h>
#include <stdio.h>
void main(void){
 TMOD=0x20; CKCON0=8; TH1=TL1=150; SCON0=0x50; TCON_TR1=1;
 while(!SCON0_RI){}
 SBUF0=SBUF0;
 while(!SCON0_TI){}
 printf("ok\n");
 for(;;){}
}`
	if err := os.WriteFile(src, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-target", "efm8sb1", "-semihosting", "-o", hex, src}); err != nil {
		t.Fatal(err)
	}
	for source, want := range map[string]string{"all": "Xok\n", "uart": "X", "semihosting": "ok\n"} {
		var output, stats bytes.Buffer
		err := simulate([]string{"-console", "-source", source, "-uart-input", "X", "-json", hex}, &output, &stats)
		if err != nil || output.String() != want || !json.Valid(stats.Bytes()) {
			t.Fatalf("%s: %q, %v", source, output.String(), err)
		}
	}
	data, err := os.ReadFile(hex)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(hex, append(data, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if err = runSim([]string{"-console", hex}, io.Discard); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatal(err)
	}
}

// A target without built-in peripherals must execute the supplied module
// for the oscillator wait and UART transmit to complete.
func TestSimPlugin(t *testing.T) {
	dir := t.TempDir()
	src, hex := filepath.Join(dir, "test.c"), filepath.Join(dir, "test.hex")
	plugin := "../../internal/peripheral/bb3.wasm"
	const code = `#include <device.h>
 void main(void){
 CLKSEL=0;
 while(!(CLKSEL&128)){}
 TMOD=0x20; CKCON0=8; TH1=TL1=150; SCON0=0x40; TCON_TR1=1;
 SBUF0='!';
 for(;;){}
 }`
	if err := os.WriteFile(src, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-target", "efm8lb1", "-sim-plugin", plugin, "-html", "-o", hex, src}); err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile(hex + ".html")
	if err != nil || !bytes.Contains(page, []byte(`"Plugin":"AGFzbQ`)) {
		t.Fatal("missing plugin in listing", err)
	}
	var output bytes.Buffer
	if err := simulate([]string{"-sim-plugin", plugin, "-console", hex}, &output, io.Discard); err != nil || output.String() != "!" {
		t.Fatal(err, output.String())
	}
	if err := simulate([]string{"-console", hex}, io.Discard, io.Discard); err == nil {
		t.Fatal("unexpected default UART")
	}
}

func TestMailboxPlugin(t *testing.T) {
	image := ihex.Image{}
	for _, ins := range testdata.Program {
		for i, b := range ins.Bytes {
			image[uint32(ins.PC+i)] = b
		}
	}
	data, err := image.Encode()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "custom.hex")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-target", "classic", "-sim-plugin", "../../internal/peripheral/testdata/mailbox.wasm", "-console", "-steps", "20"}
	for source, want := range map[string]string{"all": "AX)*H!L!", "trace": "AXHL", "mail": ")*!!"} {
		var output bytes.Buffer
		err := simulate(append(args, "-input", "mail=X", "-source", source, path), &output, io.Discard)
		if err != nil || output.String() != want {
			t.Errorf("%s: got %q, want %q, err %v", source, output.String(), want, err)
		}
	}
	for _, flags := range [][]string{{"-input", "trace=X"}, {"-source", "uart"}, {"-uart-input", "X"}} {
		if err := simulate(append(args, flags[0], flags[1], path), io.Discard, io.Discard); err == nil {
			t.Errorf("accepted %v", flags)
		}
	}
}

func TestSimInterruptPriority(t *testing.T) {
	for _, family := range []string{"classic", "efm8bb3"} {
		t.Run(family, func(t *testing.T) {
			dir := t.TempDir()
			src, hex := filepath.Join(dir, "timer.c"), filepath.Join(dir, "timer.hex")
			const program = `[[djnz51::sfr(0xA8)]] volatile unsigned char enables;
[[djnz51::sfr(0xB8)]] volatile unsigned char priority;
[[djnz51::sfr(0x88)]] volatile unsigned char flags;
volatile unsigned char setting=2;
[[djnz51::interrupt(1)]] void tick(void){}
void main(void){
 enables=0x82;
 flags=0x20;
 priority=setting;
 for(;;) flags=0x20;
}`
			if err := os.WriteFile(src, []byte(program), 0600); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"-target", family, "-o", hex, src}); err != nil {
				t.Fatal(err)
			}
			check := func(want bool) {
				t.Helper()
				var diag bytes.Buffer
				if err := simulate([]string{"-target", family, "-steps", "500", hex}, io.Discard, &diag); err != nil {
					t.Fatal(err)
				}
				msg := diag.String()
				if want && (!strings.Contains(msg, "timer.c:5: warning: interrupt vector 1 (tick) entered at PC 0x000B with priority 1, declared 0") || strings.Count(msg, "warning") != 1) || !want && msg != "" {
					t.Fatalf("warnings %q", msg)
				}
			}
			check(true)
			// A valid image with a stale companion map must still run.
			data, err := os.ReadFile(hex)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(hex, append(data, '\n'), 0600); err != nil {
				t.Fatal(err)
			}
			check(false)
		})
	}
}

func TestSimCompletion(t *testing.T) {
	for _, tc := range []struct {
		body     string
		finished bool
	}{
		{"__halt();", true},
		{"return;", true},
		{"for (;;) {}", false},
		{"if (flag) __halt(); for (;;) {}", false},
	} {
		t.Run(tc.body, func(t *testing.T) {
			dir := t.TempDir()
			src, hex := filepath.Join(dir, "finish.c"), filepath.Join(dir, "finish.hex")
			if err := os.WriteFile(src, []byte("volatile unsigned char flag; void main(void){"+tc.body+"}"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"-target", "classic", "-o", hex, src}); err != nil {
				t.Fatal(err)
			}
			check := func(want bool) {
				t.Helper()
				var b bytes.Buffer
				if err := runSim([]string{"-target", "classic", "-steps", "100", "-json", hex}, &b); err != nil {
					t.Fatal(err)
				}
				var profile struct {
					Finished, Breakpoint bool
					Instructions         int
				}
				if err := json.Unmarshal(b.Bytes(), &profile); err != nil || profile.Finished != want || profile.Breakpoint || (profile.Instructions < 100) != want {
					t.Fatal(err, b.String())
				}
			}
			check(tc.finished)
			if tc.finished {
				if err := os.WriteFile(hex+".map", []byte(`{"Target":{"Name":"classic"},"ImageSHA256":"stale","Code":{"@halt":0}}`), 0600); err != nil {
					t.Fatal(err)
				}
				check(false)
			}
		})
	}
}
