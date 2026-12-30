package mcs51

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNopSequence(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pause.c")
	if err := os.WriteFile(file, []byte("#include <djnz51.h>\nvoid main(){(djnz51_nop(), djnz51_nop(), djnz51_nop());}"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := CompileFiles([]string{file}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []byte{0, 0, 0, 0x22} {
		if b, ok := out.Image[uint32(out.Map.Code["main"]+i)]; !ok || b != want {
			t.Fatal(out.Listing)
		}
	}
}
