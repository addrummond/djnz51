package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/target"
)

func TestMeasureOnly(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "input.c")
	prefix := filepath.Join(dir, "report")
	if err := os.WriteFile(src, []byte("void main(void) {}"), 0644); err != nil {
		t.Fatal(err)
	}
	// The trial origin lies beyond the smallest device's usable flash.
	args := []string{"-target", "efm8sb10f2g", "-trial"}
	if err := compile(append(args, "-measure-only", "-o", prefix, src)); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".map", ".lst"} {
		if info, err := os.Stat(prefix + ext); err != nil || info.Size() == 0 {
			t.Fatalf("missing report %s: %v", ext, err)
		}
	}
	if err := compile(append(args, "-o", prefix+".hex", src)); err == nil {
		t.Fatal("production build accepted oversized cached image")
	}
	if err := compile([]string{"-target", "efm8sb1", "-measure-only", src}); err != nil {
		t.Fatal(err)
	}
	for _, flags := range [][]string{{"-html"}, {"-o", prefix + ".hex"}, {"-clang"}} {
		if err := compile(append([]string{"-target", "efm8sb1", "-measure-only"}, append(flags, src)...)); err == nil {
			t.Errorf("accepted %v", flags)
		}
	}
	for _, path := range []string{prefix, prefix + ".hex"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("unexpected image %s: %v", path, err)
		}
	}
}

func TestFlashReportIncludesGaps(t *testing.T) {
	dev, err := target.Parse("efm8sb10f2g")
	if err != nil {
		t.Fatal(err)
	}
	var out mcs51.Output
	out.Map.Target = dev
	out.Image = map[uint32]byte{0: 0, 2048: 1}
	if got := flashReport(out); !strings.Contains(got, "2 programmed bytes, flash span 2049/2047 bytes (2 bytes over)\nNot deployable") {
		t.Fatal(got)
	}
}
