package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/probe"
)

func TestSemihosting(t *testing.T) {
	dir := t.TempDir()
	src, hex := filepath.Join(dir, "main.c"), filepath.Join(dir, "main.hex")
	source := func(code string) {
		t.Helper()
		if err := os.WriteFile(src, []byte("#include <stdio.h>\n"+code), 0600); err != nil {
			t.Fatal(err)
		}
	}
	build := func(part string, flags ...string) error {
		args := []string{"-target", part, "-o", hex}
		return run(append(append(args, flags...), src))
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	source(`void unused(void){puts("lost");} void main(void){}`)
	if err := build("efm8sb1"); err != nil {
		t.Fatal(err)
	}
	plain := read(hex)
	if err := build("efm8sb1", "-semihosting"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(plain, read(hex)) || bytes.Contains(read(hex+".map"), []byte("__c2_output")) {
		t.Fatal("unused console costs storage")
	}
	if _, err := probe.LoadSemihostImage(hex, ""); err == nil {
		t.Fatal("accepted image without mailbox")
	}
	source(`[[djnz51::putchar]] int tx(int c){return c;} void main(void){}`)
	if err := build("efm8sb1", "-semihosting"); err == nil || !strings.Contains(err.Error(), "multiple") {
		t.Fatal(err)
	}
	source(`int main(void) {
        printf("%s\n","abcde");
        puts("");
        if(putchar(0x1ff)!=255) putchar('?');
        fflush(stdout);
        fflush(NULL);
        putchar(0);
        fflush(NULL);
        putchar('!');
        return 0;
    }`)
	for _, flags := range [][]string{{"-semihosting-buffer", "8"}, {"-semihosting", "-semihosting-buffer=0"}, {"-semihosting", "-semihosting-buffer=128"}} {
		if err := build("efm8sb1", flags...); err == nil {
			t.Fatalf("accepted %v", flags)
		}
	}
	if err := build("classic", "-semihosting"); err == nil {
		t.Fatal("classic accepted")
	}
	for _, part := range []string{"efm8lb1", "efm8ub1", "efm8ub2"} {
		if err := build(part, "-semihosting"); err != nil {
			t.Fatal(err)
		}
		if _, err := probe.LoadSemihostImage(hex, ""); err == nil {
			t.Fatal("accepted unsupported debugger target", part)
		}
	}
	for _, tc := range []struct {
		size        int
		flags, want []string
	}{
		{32, nil, []string{"abcde\n", "\n", "\xff", "\x00", "!"}},
		{3, []string{"-semihosting-buffer", "3"}, []string{"abc", "de\n", "\n", "\xff", "\x00", "!"}},
		{1, []string{"-semihosting-buffer=1"}, []string{"a", "b", "c", "d", "e", "\n", "\n", "\xff", "\x00", "!"}},
	} {
		if err := build("efm8sb1", append([]string{"-semihosting"}, tc.flags...)...); err != nil {
			t.Fatal(err)
		}
		if _, err := probe.LoadSemihostImage(hex, ""); err != nil {
			t.Fatal(err)
		}
		var m mcs51.Map
		if err := json.Unmarshal(read(hex+".map"), &m); err != nil {
			t.Fatal(err)
		}
		h := m.Semihosting
		if h.Capacity != tc.size {
			t.Fatal(h)
		}
		img, err := ihex.Parse(read(hex))
		if err != nil {
			t.Fatal(err)
		}
		c := emu.CPU{Target: m.Target}
		for a, b := range img {
			c.Code[a] = b
		}
		entry, ok := m.Code["main"]
		if !ok {
			t.Fatal("missing main entry")
		}
		for _, initial := range []int{0, tc.size} {
			c.Reset()
			initialized := false
			var got []string
			for i := 0; int(c.PC) != m.Code["@halt"]; i++ {
				if i >= 50000 {
					t.Fatal("did not terminate")
				}
				if !initialized && int(c.PC) == entry {
					// A writer interrupted just before flushing leaves a full
					// mailbox. The next write must stay inside the payload.
					if initial != 0 {
						c.IRAM[h.Length] = byte(initial)
					}
					initialized = true
				}
				if int(c.PC) == h.Breakpoint {
					n := int(c.IRAM[h.Length])
					if n < 1 || n > tc.size {
						t.Fatal(n)
					}
					got = append(got, string(c.IRAM[h.Buffer:h.Buffer+n]))
				}
				if err := c.Step(); err != nil {
					t.Fatal(err)
				}
			}
			if !initialized || !slices.Equal(got, tc.want) || c.IRAM[h.Length] != 0 {
				t.Fatalf("capacity %d, initial length %d: got %q want %q", tc.size, initial, got, tc.want)
			}
		}
	}
	if _, err := probe.LoadSemihostImage(hex, "efm8sb10f4g"); err == nil {
		t.Fatal("accepted conflicting target")
	}
	if err := os.WriteFile(hex, append(read(hex), '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := probe.LoadSemihostImage(hex, ""); err == nil {
		t.Fatal("accepted stale map")
	}
}

func TestSemihostDigits(t *testing.T) {
	dir := t.TempDir()
	hex := filepath.Join(dir, "digits.hex")
	if err := run([]string{"-target", "efm8sb1", "-max-threads", "2", "-DNDEBUG", "-semihosting", "-html", "-o", hex, "../../benchmarks/threads/digits.c"}); err != nil {
		t.Fatal(err)
	}
	if _, err := probe.LoadSemihostImage(hex, ""); err != nil {
		t.Fatal(err)
	}
	listing, err := os.ReadFile(hex + ".lst")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(listing, []byte("INLINE NOP")) != 1 || bytes.Contains(listing, []byte("uart_tx")) {
		t.Fatal("expected one shared trap and no UART backend")
	}
}
