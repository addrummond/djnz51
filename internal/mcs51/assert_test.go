package mcs51

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/sim"
)

func TestAssertHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "assert.c")
	const src = `#include <assert.h>
volatile unsigned char command, sample, response;
void main(void){
 for(;;){
  unsigned char n=sample;
  assert(command != 3 && (++n || ++n));
  response=n;
 }
}`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	paths := []string{path}
	on, err := CompileFiles(paths, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	off, err := CompileFiles(paths, nil, []string{"NDEBUG=0"}, false)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := Compile([]byte(strings.Replace(strings.TrimPrefix(src, "#include <assert.h>"), "assert(command != 3 && (++n || ++n));", "", 1)), false)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(off.Image, empty.Image) || strings.Contains(off.Listing, "Trap:") {
		t.Fatal(off.Listing)
	}
	const note = "Trap: assert(command != 3 && (++n || ++n))"
	var trap uint16
	for _, line := range strings.Split(on.Listing, "\n") {
		if strings.Contains(line, note) {
			if _, err := fmt.Sscanf(line, "%x", &trap); err != nil {
				t.Fatal(err)
			}
		}
	}
	if trap == 0 || on.Image[uint32(trap)] != 0x80 || on.Image[uint32(trap)+1] != 0xfe {
		t.Fatal(on.Listing)
	}
	hex := path + ".hex"
	if err := on.Write(hex); err != nil {
		t.Fatal(err)
	}
	m := on.Map
	box := sim.Mailbox{Ready: uint16(m.Code["main"]), Done: trap, Command: uint16(m.Data["command"]), Sample: uint16(m.Data["sample"]), Response: uint16(m.Data["response"])}
	got, err := sim.Run(hex, box, []sim.Command{{Command: 1, Sample: 0}, {Command: 1, Sample: 255}, {Command: 1, Sample: 40}, {Command: sim.Finish}})
	if err != nil || !bytes.Equal(got, []byte{1, 1, 41}) {
		t.Fatal(got, err)
	}
}

func TestAssertReinclude(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hook.c")
	const src = `#define NDEBUG
#include <assert.h>
volatile unsigned char n;
void ignored(void){assert(undeclared);}
#undef NDEBUG
#define DJNZ51_ASSERT_HANDLER report
#include <assert.h>
[[djnz51::assert_handler]] static void fallback(void){n=77;}
void report(void){n=23;}
void main(void){ignored();assert(1);assert(0);n=99;}`
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := CompileFiles([]string{path}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.Listing, "Trap:") != 1 || !strings.Contains(out.Listing, "Trap: assert(0)") || !strings.Contains(out.Listing, " 23]") || strings.Contains(out.Listing, " 77]") || strings.Contains(out.Listing, " 99]") {
		t.Fatal(out.Listing)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(src, "void report(void){n=23;}", "int report(void){return 1;}", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := CompileFiles([]string{path}, nil, nil, false); err == nil || !strings.Contains(err.Error(), "assertion handler") {
		t.Fatal(err)
	}
}

func TestAssertHandlerAttribute(t *testing.T) {
	dir := t.TempDir()
	file := func(name, src string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	app := file("app.c", `#include <assert.h>
volatile unsigned char count;
void main(void){ assert(1); assert(0); count=99; }`)
	hook := file("hook.c", `extern volatile unsigned char count;
[[djnz51::assert_handler]] static void report(void){ ++count; }`)
	for _, paths := range [][]string{{app, hook}, {hook, app}} {
		out, err := CompileFiles(paths, nil, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		cpu := atomicCPU(out)
		for range 1000 {
			if err := cpu.Step(); err != nil {
				t.Fatal(err)
			}
		}
		if got := cpu.IRAM[out.Map.Data["count"]]; got != 1 || !strings.Contains(out.Listing, "Trap: assert(0)") || cpu.Code[cpu.PC] != 0x80 || cpu.Code[cpu.PC+1] != 0xfe {
			t.Fatalf("count=%d pc=%x\n%s", got, cpu.PC, out.Listing)
		}
	}
	off, err := CompileFiles([]string{app, hook}, nil, []string{"NDEBUG"}, false)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := CompileFiles([]string{app}, nil, []string{"NDEBUG"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(off.Image, plain.Image) {
		t.Fatal("unused assertion handler changed the NDEBUG image")
	}

	other := file("other.c", `[[djnz51::assert_handler]] void fault(void){}`)
	_, err = CompileFiles([]string{app, hook, other}, nil, []string{"NDEBUG"}, false)
	for _, want := range []string{"multiple assertion handlers", "report", "fault", "hook.c", "other.c"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q in %v", want, err)
		}
	}
}

func TestAssertMetadata(t *testing.T) {
	dir := t.TempDir()
	app, hook := filepath.Join(dir, "main.c"), filepath.Join(dir, "hook.c")
	if err := os.WriteFile(app, []byte(`#include <assert.h>
volatile unsigned char input, output;
void main(void) {
#line 300 "drivers/sensor.c"
 assert(input != 0);
#line 519 "board/safety.c"
 assert(input == 0);
}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		params, body string
		want         [2]string
	}{
		{"unsigned line", "output=line>>8; output=line;", [2]string{"\x01\x2c", "\x02\x07"}},
		{"const char *file, unsigned line", "while (*file) output=*file++; output=line>>8; output=line;", [2]string{"sensor.c\x01\x2c", "safety.c\x02\x07"}},
		{"const char *file, unsigned line, const char *expr", `printf("%s:%u: assertion failed: %s\n", file, line, expr);`,
			[2]string{"sensor.c:300: assertion failed: input != 0\n", "safety.c:519: assertion failed: input == 0\n"}},
	} {
		src := `#include <stdio.h>
extern volatile unsigned char output;
[[djnz51::putchar]] static int write_byte(int c) {output=c; return c;}
[[djnz51::assert_handler]] static void log_fault(` + tc.params + "){" + tc.body + "}"
		if err := os.WriteFile(hook, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := CompileFiles([]string{app, hook}, nil, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range tc.want {
			m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
			m.start()
			cpu := &m.cpu
			cpu.IRAM[out.Map.Data["input"]] = byte(i)
			var got []byte
			cpu.OnWrite = func(addr, value byte) {
				if int(addr) == int(out.Map.Data["output"]) {
					got = append(got, value)
				}
			}
			for range 50000 {
				if err := cpu.Step(); err != nil {
					t.Fatal(err)
				}
			}
			if string(got) != want {
				t.Fatalf("%s: got %q want %q", tc.params, got, want)
			}
		}
	}
}
