package bench

import (
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/sim"
)

func TestSamplingOracleBoundaries(t *testing.T) {
	var o samplingOracle
	expect := func(reading uint16, result byte, want samplingOracle) {
		t.Helper()
		got := o.measure(reading)
		if got != result || o != want {
			t.Fatalf("after reading %d, result %d and state %+v, want %d and %+v", reading, got, o, result, want)
		}
	}
	seed := func(command, value byte) {
		t.Helper()
		if got := o.step(sim.Command{Command: command, Sample: value}); got != 0 {
			t.Fatalf("seed command %d reported %d, want zero", command, got)
		}
	}

	expect(400, 0, samplingOracle{exit: 1})
	expect(401, 0, samplingOracle{total: 50, count: 1, max: 50, exit: 7, active: true})
	activeComplete := samplingOracle{total: 50, count: 1, max: 50, exit: 3, active: true}
	expect(320, 2, activeComplete)
	expect(982, 3, activeComplete)

	seed(seedLow, 250)
	seed(seedMid, 255)
	seed(seedHigh, 6)
	seed(seedCount, 255)
	expect(321, 0, samplingOracle{total: 0x070022, count: 256, max: 50, exit: 7, active: true})

	seed(seedLow, 250)
	seed(seedMid, 255)
	seed(seedHigh, 255)
	expect(981, 0, samplingOracle{total: 116, count: 257, max: 122, exit: 7, active: true})

	seed(seedNearWrap, 254)
	expect(400, 0, samplingOracle{total: 166, count: 65535, max: 122, exit: 7, active: true})
	expect(319, 2, samplingOracle{total: 166, count: 65535, max: 122, exit: 3, active: true})
	expect(401, 1, samplingOracle{total: 166, max: 122, status: 1, exit: 3, active: true})
	expect(321, 1, samplingOracle{total: 206, count: 1, max: 122, status: 1, exit: 7, active: true})

	seed(sim.Reset, 0)
	if o != (samplingOracle{}) {
		t.Fatalf("reset leaves %+v", o)
	}
}

func TestLiveSamplingLayouts(t *testing.T) {
	w := sampling
	w.units = []string{"../../benchmarks/sampling.c"}
	program, err := mcs51.ParseFiles(w.units, w.includes, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"auto", "DATA", "IDATA", "XDATA"} {
		t.Run(label, func(t *testing.T) {
			var fixed map[string]string
			if label != "auto" {
				fixed = map[string]string{"adcbuf": label}
			}
			out, err := mcs51.CompilePlaced(w.units, w.includes, nil, true, fixed)
			if err != nil {
				t.Fatal(err)
			}
			loc, found := out.Map.Placement.Locations["adcbuf"]
			if !found || fixed != nil && loc.Space.String() != label {
				t.Fatalf("adcbuf allocated at %+v", loc)
			}
			if err = checkOutput(w, program, out, filepath.Join(t.TempDir(), "sampling.hex")); err != nil {
				t.Fatal(err)
			}
		})
	}
}
