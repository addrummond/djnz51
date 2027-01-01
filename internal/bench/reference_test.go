package bench

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/sim"
)

func TestVectors(t *testing.T) {
	cmds, want := vectors()
	age := 10
	if len(cmds) != len(want)+1 || cmds[len(want)].Command != sim.Finish {
		t.Fatal("bad completion")
	}
	for i, c := range cmds[:len(want)] {
		switch c.Command {
		case sim.Reset:
			age = 10
		case sim.Sample:
			if c.Sample != 0 {
				age = 0
			} else {
				age++
			}
		default:
			t.Fatalf("bad command %d", i)
		}
		if (age < 10) != (want[i] == 1) {
			t.Fatalf("output %d: age %d, want %d", i, age, want[i])
		}
	}
}

func TestPixelBatches(t *testing.T) {
	batches := pixelBatches()
	if len(batches) != 33 {
		t.Fatalf("pixel batches = %d, want 33", len(batches))
	}
	table := [16]byte{0, 3, 12, 15, 48, 51, 60, 63, 192, 195, 204, 207, 240, 243, 252, 255}
	seen := map[byte]bool{}
	for _, b := range batches {
		if len(b.Commands) != 257 || len(b.Want) != 256 || b.Commands[256].Command != sim.Finish {
			t.Fatal("each pixel batch needs all 256 samples and a finish command")
		}
		command := b.Commands[0].Command
		if seen[command] || command != 1 && (command < 16 || command > 47) {
			t.Fatalf("duplicate or invalid pixel command %d", command)
		}
		seen[command] = true
		for x, input := range b.Commands[:256] {
			if input.Command != command || int(input.Sample) != x {
				t.Fatalf("unexpected input %+v for pixel case %d/%d", input, command, x)
			}
			shift := 1 << (command % 8)
			want := byte(x)
			switch command / 8 {
			case 0:
				want = table[x%16]
			case 2:
				want = byte(x * shift)
			case 3:
				want = byte(x / shift)
			case 4:
				want = table[(x*shift)%16]
			case 5:
				want = table[(x/shift)%16]
			}
			if b.Want[x] != want {
				t.Fatalf("pixel case %d/%d = %d, want %d", command, x, b.Want[x], want)
			}
		}
	}
}

func TestReferenceInputs(t *testing.T) {
	t.Chdir("../..")
	for _, w := range []workload{debounce, sampling, pixels, format, combined} {
		src, err := readInputs(w)
		if err != nil {
			t.Fatal(err)
		}
		initial := src.sourceHash()
		found := false
		for i, original := range src.files {
			if original.Name == "stdint.h" {
				found = true
			}
			src.files[i].Data = append(append([]byte(nil), original.Data...), ' ')
			if src.sourceHash() == initial {
				t.Errorf("%s: changing %s leaves hash unchanged", w.name, original.Name)
			}
			src.files[i] = original
		}
		if !found {
			t.Errorf("%s: missing stdint.h", w.name)
		}
	}
}

func TestMailboxUsesEntryModuleLineAddresses(t *testing.T) {
	src := []byte("#include \"pixels.h\"\nrequest = command;\nwhile (1) {}")
	listing := []byte(`
  -------         MODULE        PIXELS
  C:0815H         LINE#         2
  C:0818H         LINE#         3
  -------         ENDMOD        PIXELS
  -------         MODULE        TEST
  D:0008H         PUBLIC        COMMAND
  D:0009H         PUBLIC        SAMPLE
  D:000AH         PUBLIC        RESPONSE
  C:0800H         LINE#         2
  C:0802H         LINE#         3
  -------         ENDMOD        TEST
`)
	box, err := mailbox(src, listing)
	if err != nil || box.Ready != 0x800 || box.Done != 0x802 {
		t.Fatalf("entry mailbox = %+v, err = %v", box, err)
	}
}

func TestRejectStaleReference(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	src := inputs{workload: debounce, files: []sourceFile{{"test.c", []byte("request = command;\nwhile (1) {}")}}}
	listing := []byte(" D:0008H PUBLIC COMMAND\n D:0009H PUBLIC SAMPLE\n D:000AH PUBLIC RESPONSE\n C:0800H LINE# 1\n C:0802H LINE# 2\n")
	b, err := (ihex.Image{0: 2, 1: 8, 2: 0, 0x800: 0xe5, 0x801: 8, 0x802: 0x80, 0x803: 0xfe}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	write("test.hex", b)
	write("TEST.M51", listing)
	m, err := inspect(dir, src, []string{"compiler", "linker", "converter"}, flags("SIZE"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Bytes != 7 || m.Mailbox.Ready != 0x800 {
		t.Fatal(m)
	}
	saved, _ := json.Marshal(m)
	write("manifest.json", saved)
	stale := inputs{workload: debounce, files: []sourceFile{{"test.c", append(append([]byte(nil), src.entry()...), ' ')}}}
	if _, err = load(dir, stale); err == nil || err.Error() != "stale or mismatched reference" {
		t.Fatal(err)
	}
	write("TEST.M51", append(listing, ' '))
	if _, err = load(dir, src); err == nil || err.Error() != "stale or mismatched reference" {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(dir, "test.hex")); err != nil {
		t.Fatal(err)
	}
	if _, err = load(dir, src); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestOptionalKeilConfiguration(t *testing.T) {
	t.Setenv("DJNZ51_KEIL_BIN", "")
	_, configErr := configureKeil()
	for _, err := range []error{configErr, Random("arithmetic", 1, 1, false, true, false), Random("signed", 1, 1, false, false, true)} {
		if err == nil || !strings.Contains(err.Error(), "DJNZ51_KEIL_BIN") {
			t.Fatalf("missing toolchain: %v", err)
		}
	}
	bin := t.TempDir()
	t.Setenv("DJNZ51_KEIL_BIN", bin)
	for _, name := range []string{"C51.EXE", "bl51.exe", "oh51.exe"} {
		if err := os.WriteFile(filepath.Join(bin, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("DJNZ51_WINE", filepath.Join(bin, "missing"))
	if _, err := configureKeil(); err == nil || !strings.Contains(err.Error(), "DJNZ51_WINE") {
		t.Fatalf("missing Wine: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DJNZ51_WINE", exe)
	t.Setenv("DJNZ51_WINEPREFIX", filepath.Join(bin, "custom prefix"))
	k, err := configureKeil()
	if err != nil {
		t.Fatal(err)
	}
	if k.paths["BL51.EXE"] != filepath.Join(bin, "bl51.exe") || k.prefix != os.Getenv("DJNZ51_WINEPREFIX") || k.wine != exe {
		t.Fatalf("unexpected configuration: %+v", k)
	}
}
