package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMeasureOversizedImage(t *testing.T) {
	src := []byte("void main(){" + strings.Repeat("__djnz51_nop();", 8192) + "}")
	out, err := MeasureUnits([]ir.Unit{{Name: "large.c", Source: src}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.FunctionBytes["main"] != 8193 {
		t.Fatal(out.Map.FunctionBytes)
	}
	prefix := filepath.Join(t.TempDir(), "large")
	if err := out.WriteReport(prefix); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".map", ".lst"} {
		if info, err := os.Stat(prefix + ext); err != nil || info.Size() == 0 {
			t.Errorf("missing report %s: %v", ext, err)
		}
	}
	if out.CheckFlash() == nil || out.Write(filepath.Join(t.TempDir(), "large.hex")) == nil {
		t.Fatal("published oversized firmware")
	}
	if _, err := Compile(src, false); err == nil {
		t.Fatal("device build accepted oversized firmware")
	}
}
