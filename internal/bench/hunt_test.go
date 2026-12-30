package bench

import (
	"bytes"
	"github.com/addrummond/djnz51/internal/target"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestHuntKernels(t *testing.T) {
	for name, makeKernel := range kernels {
		t.Run(name, func(t *testing.T) {
			for seed := uint64(1); seed <= 8; seed++ {
				g := genes(seed)
				samples := make([]byte, 256)
				for i := range samples {
					samples[i] = byte(i)
				}
				for _, alt := range []bool{false, true} {
					k := makeKernel(g, alt)
					if !bytes.Equal(k.trace(samples).Want, makeKernel(g, !alt).trace(samples).Want) {
						t.Fatal("variant oracle")
					}
					profile, _ := target.Parse("efm8lb12f64e")
					if err := executeProbe(t.TempDir(), profile, "normal", k, k.trace(samples), new(outcome), map[string]bool{}); err != nil {
						t.Fatalf("seed %d: %v", seed, err)
					}
					if os.Getenv("DJNZ51_TEST_CLANG") != "1" {
						continue
					}
					dir := t.TempDir()
					src := k.source + "\nB seen[6];\n#include <stdio.h>\nint main(void){for(unsigned i=0;i<256;i++){probe(i);fwrite(seen,1,6,stdout);}return 0;}\n"
					path := filepath.Join(dir, "probe.c")
					if err := os.WriteFile(path, []byte(src), 0600); err != nil {
						t.Fatal(err)
					}
					binary := filepath.Join(dir, "probe")
					if out, err := exec.Command("clang", "-std=c11", "-O2", path, "-o", binary).CombinedOutput(); err != nil {
						t.Fatalf("%s %v", out, err)
					}
					got, err := exec.Command(binary).Output()
					if err != nil || !bytes.Equal(got, k.trace(samples).Want) {
						t.Fatalf("host oracle seed %d: %v", seed, err)
					}
				}
			}
		})
	}
}

func TestHuntOverride(t *testing.T) {
	g := Genes{Steps: [6]byte{1, 3, 91, 12}}
	if got := tableKernel(g, false).eval(1); got[5] != 2 {
		t.Fatal(got)
	}
}

func TestHuntReduction(t *testing.T) {
	g := Genes{Shape: 255, Salt: 100, Mask: 90, Steps: [6]byte{1, 2, 3, 4, 5, 6}}
	// A controlled defect drops the third sequenced side effect. The
	// predicate models a mismatch that requires that operation and aliasing.
	calls := 0
	reduced := reduceGenes(g, func(v Genes) bool { calls++; return v.Shape&1 != 0 && v.Steps[2] == 3 })
	if reduced.Shape != 1 || reduced.Salt != 0 || reduced.Mask != 0 || reduced.Steps != [6]byte{0, 0, 3, 0, 0, 0} || calls > 22 {
		t.Fatal(reduced, calls)
	}
}
