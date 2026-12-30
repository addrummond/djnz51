package bench

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/place"
	"github.com/addrummond/djnz51/internal/sim"
)

func TestDisplayGlyphs(t *testing.T) {
	for _, tc := range []struct {
		v      uint32
		places int
		want   []byte
	}{
		{0, 0, []byte{1}},
		{5, 3, []byte{1, 0x47, 1, 1, 26}},
		{100, 2, []byte{6, 0x47, 1, 1}},
		{0xffffffff, 9, []byte{21, 0x47, 11, 46, 21, 46, 31, 36, 11, 46, 26}},
	} {
		if got := glyphs(tc.v, tc.places); !bytes.Equal(got, tc.want) {
			t.Errorf("glyphs(%d,%d) = %v, want %v", tc.v, tc.places, got, tc.want)
		}
	}
	for _, w := range []workload{format, combined} {
		total := 0
		for _, b := range w.batches() {
			if len(b.Commands) != len(b.Want)+1 || b.Commands[len(b.Want)].Command != sim.Finish {
				t.Fatalf("%s: malformed batch", w.name)
			}
			total += len(b.Want)
		}
		t.Logf("%s: %d responses", w.name, total)
	}
}

// The enlarged frame forces an automatic spill while retaining the same
// transaction stream and expected outputs as the primary combined image.
func TestCombinedPressure(t *testing.T) {
	rooted := func(paths []string) []string {
		var result []string
		for _, p := range paths {
			result = append(result, filepath.Join("../..", p))
		}
		return result
	}
	paths, includes := rooted(combined.units), rooted(combined.includes)
	defines := []string{"FRAME_BYTES=120"}
	p, err := mcs51.ParseFiles(paths, includes, defines)
	if err != nil {
		t.Fatal(err)
	}
	out, err := mcs51.CompileFiles(paths, includes, defines, true)
	if err != nil {
		t.Fatal(err)
	}
	loc := out.Map.Placement.Locations["u0.frame"]
	if loc.Space != place.IDATA && loc.Space != place.XDATA {
		t.Fatalf("expected a spill of the 120-byte frame, got %+v", loc)
	}
	t.Logf("%d bytes, RAM %d + stack %d, frame %+v", len(out.Image), out.Map.RAM, out.Map.Stack, loc)
	if err := checkOutput(combined, p, out, filepath.Join(t.TempDir(), "pressure.hex")); err != nil {
		t.Fatal(err)
	}
}

func TestLocalFormatter(t *testing.T) {
	paths := []string{"../../benchmarks/format/main.c", "testdata/local_format.c"}
	includes := []string{"../../benchmarks/format"}
	p, err := mcs51.ParseFiles(paths, includes, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, trial := range []bool{false, true} {
		out, err := mcs51.CompileFiles(paths, includes, nil, trial)
		if err != nil {
			t.Fatal(err)
		}
		m := out.Map
		if m.FrameBase["u1.append_char"] != m.FrameBase["u1.format_uint32_with_dps"] || m.Frames["u1.append_char"] == 0 {
			t.Fatalf("missing local frame overlay: %+v", m.FrameBase)
		}
		t.Logf("trial=%v: %d bytes, RAM %d + stack %d, frames %v", trial, len(out.Image), m.RAM, m.Stack, m.Frames)
		if err := checkOutput(format, p, out, filepath.Join(t.TempDir(), "local.hex")); err != nil {
			t.Fatal(err)
		}
	}
}
