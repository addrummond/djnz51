package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/addrummond/djnz51/internal/ihex"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestCompileAndInvalidate(t *testing.T) {
	dir := t.TempDir()
	src, out := filepath.Join(dir, "input.c"), filepath.Join(dir, "output.hex")
	args := []string{"-trial", "-o", out, src}
	if err := os.WriteFile(src, []byte("void main(void) { while(1) {} }"), 0600); err != nil {
		t.Fatal(err)
	}
	var first []byte
	for i := 0; i < 2; i++ {
		if err := runDevice(args); err != nil {
			t.Fatal(err)
		}
		var all []byte
		for _, suffix := range []string{"", ".lst", ".map"} {
			b, err := os.ReadFile(out + suffix)
			if err != nil || len(b) == 0 {
				t.Fatalf("%s: %v", suffix, err)
			}
			if suffix == "" {
				img, e := ihex.Parse(b)
				if e != nil || img[0] != 2 || img[1] != 8 {
					t.Fatalf("invalid trial vector: %v", e)
				}
			}
			all = append(all, b...)
		}
		if i == 0 {
			first = all
		} else if !bytes.Equal(first, all) {
			t.Fatal("builds differ")
		}
	}
	if err := os.WriteFile(src, []byte("void main(void) { main(); }"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runDevice(args); err == nil {
		t.Fatal("recursive program compiled")
	}
	for _, suffix := range []string{"", ".lst", ".map"} {
		if _, err := os.Stat(out + suffix); !os.IsNotExist(err) {
			t.Fatalf("stale %s output", suffix)
		}
	}
}

func TestMultipleFiles(t *testing.T) {
	dir := t.TempDir()
	inc := filepath.Join(dir, "include")
	if err := os.Mkdir(inc, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, contents string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("include/math.h", "unsigned char mask(unsigned char v);\n")
	main := write("main.c", `#include <math.h>
#define PRIVATE 23
volatile unsigned char result, input;
void main(void) { result = mask(input + PRIVATE); }
`)
	helper := write("helper.c", `#include "math.h"
#ifdef PRIVATE
#error macro leaked
#endif
unsigned char mask(unsigned char v){return v & MASK;}
`)
	output := filepath.Join(dir, "out.hex")
	if err := runDevice([]string{"--recursion-stack", "0", "-I" + inc, "-trial", "-DMASK=15", "-o", output, main, helper}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(output + ".map")
	if err != nil || !bytes.Contains(b, []byte(`"mask"`)) {
		t.Fatalf("missing helper: %v %s", err, b)
	}
	if err := runDevice([]string{"-I", inc, "-D", "MASK=15", "-o", output, main}); err == nil {
		t.Fatal("unresolved call accepted")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("stale HEX")
	}
}

func TestHeaderSourcePosition(t *testing.T) {
	dir := t.TempDir()
	main, header := filepath.Join(dir, "entry.c"), filepath.Join(dir, "api.h")
	if err := os.WriteFile(header, []byte("\nunsigned char bad(;\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, []byte("#include \"api.h\"\nvoid main(void) {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	err := runDevice([]string{"-o", filepath.Join(dir, "out.hex"), main})
	if err == nil || !strings.HasPrefix(err.Error(), header+":2:") {
		t.Fatalf("wrong source diagnostic: %v", err)
	}
}

func TestInterruptAndHotAttribute(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "timer.c")
	path := filepath.Join(dir, "timer.hex")
	if err := os.WriteFile(src, []byte(`
 volatile unsigned int counter;
 volatile unsigned char scaled;
 [[djnz51::hot]] void timer(){scaled=counter>>3;}
 void pulse(){++counter;}
 void main(){while(true){}}
 `), 0600); err != nil {
		t.Fatal(err)
	}
	build := func(flags ...string) []byte {
		t.Helper()
		if err := runDevice(append(flags, "-o", path, src)); err != nil {
			t.Fatal(err)
		}
		var result []byte
		for _, suffix := range []string{"", ".map", ".lst"} {
			buf, err := os.ReadFile(path + suffix)
			if err != nil {
				t.Fatal(err)
			}
			result = append(result, buf...)
		}
		return result
	}
	first := build("-irq", "1=timer", "-irq", "0=pulse")
	second := build("-irq=0=pulse", "-irq=1=timer")
	if !bytes.Equal(first, second) || !bytes.Contains(first, []byte(`"Kind": "shift"`)) || !bytes.Contains(first, []byte("RETI")) {
		t.Fatal("binding order changed output or missing IRQ/speed code")
	}
	high := build("-irq", "1:1=timer", "-irq", "0:0=pulse")
	if bytes.Equal(first, high) || !bytes.Contains(high, []byte("75 B8 02")) || !bytes.Contains(high, []byte(`"Priority": 1`)) {
		t.Fatal("missing priority setup")
	}
	for _, args := range [][]string{{"-irq", "1:2=timer"}, {"-irq", "1:=timer"}, {"-irq", "1=timer", "-irq", "1=pulse"}, {"-irq", "5=pulse"}, {"-irq", "1"}, {"-irq", "0=wrong"}, {"-hot", "timer"}} {
		if err := runDevice(append(args, "-o", path, src)); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestFirmwareHeaderIdioms(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "driver.c")
	const code = `#define TARGET_HEADER <limits.h>
#include TARGET_HEADER
#include <iso646.h>
#include <stdnoreturn.h>
#include <stdint.h>
#define CHECK(expr) _Static_assert(expr, #expr)
#define CALL(fn, ...) fn(__VA_ARGS__)
#define MASK(n) ((1U << (n)) - 1U)
#if CHAR_BIT != 8 || MASK(CHAR_BIT) != 0377
#error bad target
#endif
CHECK(USHRT_MAX == 0177777);
static inline void set(uint8_t *restrict p, uint8_t value) {
    p[0] = value bitand 077;
}
static noreturn void halt(void) { for (;;) {} }
uint8_t buf[2];
void main(void) {
    CALL(set, buf, 0101);
    if (buf[0] not_eq 1) halt();
    for (;;) {}
}
`
	if err := os.WriteFile(src, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runDevice([]string{"-o", filepath.Join(dir, "driver.hex"), src}); err != nil {
		t.Fatal(err)
	}
}

func TestHTMLListing(t *testing.T) {
	dir := t.TempDir()
	src, out := filepath.Join(dir, "src.c"), filepath.Join(dir, "out.hex")
	put := func(text string) {
		t.Helper()
		if err := os.WriteFile(src, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("volatile int counter; void main(void){counter=13;}\n")
	args := []string{"-o", out, src}
	if err := runDevice(args); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(out + ".html"); !os.IsNotExist(err) {
		t.Fatal("unexpected HTML")
	}
	args = append([]string{"-html"}, args...)
	if err := runDevice(args); err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile(out + ".html")
	if err != nil || !bytes.Contains(html, []byte("counter=13")) {
		t.Fatal("missing listing", err)
	}
	if !bytes.Contains(html, []byte(`href="#memory"`)) || !bytes.Contains(html, []byte(`"Size":2,"Name":"counter"`)) {
		t.Fatal("missing memory map link or counter allocation")
	}
	if err := runDevice(append(args, out+".html")); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatal(err)
	}
	put("int broken=;")
	if err := runDevice(args); err == nil {
		t.Fatal("accepted invalid C")
	}
	if _, err := os.Stat(out + ".html"); !os.IsNotExist(err) {
		t.Fatal("stale HTML")
	}
}

func TestSpeedLevelsAndProfile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "profile.c")
	out := filepath.Join(dir, "out.hex")
	profile := filepath.Join(dir, "profile.json")
	put := func(value string) {
		t.Helper()
		if err := os.WriteFile(src, []byte("static const unsigned char table[]={"+value+",2};volatile unsigned char x;unsigned char twice(unsigned char n){return n+n;}[[djnz51::hot(3)]] void main(){x=table[x&1];for(unsigned char i=0;i<4;++i){x=twice(x);}}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("1")
	build := func(args ...string) []byte {
		t.Helper()
		if err := runDevice(append(args, "-o", out, src)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out + ".map")
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for level := range 4 {
		m := build("-speed", strconv.Itoa(level))
		if bytes.Contains(m, []byte(`"Speed"`)) != (level > 0) || bytes.Contains(m, []byte(`"Kind": "inline"`)) != (level >= 2) || bytes.Contains(m, []byte(`"Kind": "loop"`)) != (level == 3) {
			t.Fatalf("level %d: %s", level, m)
		}
	}
	baseline := build("-speed=0")
	var symbols struct{ Code map[string]int }
	if err := json.Unmarshal(baseline, &symbols); err != nil {
		t.Fatal(err)
	}
	hex, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	input := fmt.Sprintf(`{"Target":"efm8sb10f8g","ImageSHA256":"%x","Profile":[{"PC":%d,"Hits":7}]}`, sha256.Sum256(hex), symbols.Code["main"])
	if err := os.WriteFile(profile, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	if m := build("-profile", profile, "-html"); !bytes.Contains(m, []byte(`"main": 21`)) {
		t.Fatal(string(m))
	}
	if err := run([]string{"-target", "efm8sb10f4g", "-o", out, "-profile", profile, src}); err == nil || !strings.Contains(err.Error(), "matching") {
		t.Fatalf("cross-target profile: %v", err)
	}
	put("3")
	if err := runDevice([]string{"-o", out, "-profile", profile, src}); err == nil || !strings.Contains(err.Error(), "matching") {
		t.Fatalf("stale table profile: %v", err)
	}
	if err := runDevice([]string{"-o", out, "-speed=4", src}); err == nil {
		t.Fatal("accepted invalid level")
	}
}

func runDevice(args []string) error { return run(append([]string{"-target=efm8sb10f8g"}, args...)) }

func TestRequiredTarget(t *testing.T) {
	dir := t.TempDir()
	src, out := filepath.Join(dir, "input.c"), filepath.Join(dir, "out.hex")
	put := func(s string) {
		t.Helper()
		if err := os.WriteFile(src, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	build := func(flags ...string) error { return run(append(flags, "-o", out, src)) }
	put(`#if !defined(__CIP51__) || !defined(__EFM8SB1__) || !defined(__EFM8SB10F4G__)
#error wrong device
#endif
void main(void) {}`)
	if err := build("-target", "EFM8SB10F4G"); err != nil {
		t.Fatal(err)
	}
	for _, flags := range [][]string{nil, {"-target=typo"}} {
		if err := build(flags...); err == nil || !strings.Contains(err.Error(), "target") {
			t.Fatal(err)
		}
		if _, err := os.Stat(out); err != nil {
			t.Fatal(err)
		}
	}
	put("void main(void){}")
	if err := build("-target=efm8sb10f4g", "-trial"); err != nil {
		t.Fatal(err)
	}
	if err := build("-target=efm8sb10f2g", "-trial"); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatal(err)
	}
	put("[[djnz51::xdata]] volatile unsigned char a; void main(void){a=1;}")
	if err := build("-target=efm8sb1"); err != nil {
		t.Fatal(err)
	}
	if err := build("-target=efm8sb10f2g"); err == nil || !strings.Contains(err.Error(), "XDATA") {
		t.Fatal(err)
	}
}

func TestSubcommands(t *testing.T) {
	for _, args := range [][]string{
		{"sim", "-target", "classic", "-steps", "1", "../../internal/sim/smoke.hex"},
		{"bench", "smoke"},
		{"bench", "-h"},
	} {
		if err := run(args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
}
