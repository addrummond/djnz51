package bench

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/sim"
)

// The same sample may read history written by a much earlier sample.
// Deleting that write must change the Go result and reject the edit.
func TestReductionReplaysHistory(t *testing.T) {
	const seed = 41
	_, full := generatePromotion(seed)
	i := 16 // The second sample 0.
	e := &traceMismatch{i, full.Commands[i], full.Want[i] ^ 1, full.Want[i]}
	attempts := 0
	best, err := minimize(generatePromotion, seed, e, func(_ string, b batch) ([]byte, error) {
		attempts++
		got := slices.Clone(b.Want)
		got[len(got)-2] ^= 1
		return got, nil
	})
	if err != nil || !bytes.Equal(best.samples, []byte{0, 128, 0}) || attempts > 45 {
		t.Fatal(err, best, attempts)
	}
	_, again := generatePromotion(seed, best)
	if again.Want[4] != e.want || again.Want[0] == e.want {
		t.Fatal(again)
	}
	got := slices.Clone(again.Want)
	got[4] = e.got
	if !e.matches(again, got) {
		t.Fatal("lost original mismatch")
	}
	got[0] ^= 1
	if e.matches(again, got) {
		t.Fatal("accepted an earlier mismatch")
	}
	ioErr := errors.New("simulator unavailable")
	if reduceFailure(ioErr, nil, "", 0, "") != ioErr {
		t.Fatal("tried to reduce a simulator error")
	}
}

func TestLiveReduction(t *testing.T) {
	// Inject a single faulty C computation. Keep the Go model correct.
	faulty := func(seed uint64, opts ...reduction) (string, batch) {
		src, b := generateMutation(seed, opts...)
		return strings.Replace(src, "    return ", "    if (x == 771u) return 1;\n    return ", 1), b
	}
	const seed = 1605
	orig, b := faulty(seed)
	e := &traceMismatch{6, b.Commands[6], 1, b.Want[6]}
	dir := t.TempDir()
	err := reduceFailure(e, faulty, dir, seed, "seeded")
	if !errors.Is(err, e) || !strings.Contains(err.Error(), "reproducer in") {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(dir, "reduced-seeded", name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if code := read("mix.c"); len(code) >= len(orig) {
		t.Fatal("source did not shrink")
	}
	var trace struct {
		Mailbox   sim.Mailbox
		Commands  []sim.Command
		Want, Got []int
	}
	if err := json.Unmarshal(read("trace.json"), &trace); err != nil {
		t.Fatal(err)
	}
	if len(trace.Commands) != 3 || trace.Commands[0] != e.command || trace.Commands[2].Command != sim.Finish || len(trace.Want) != 2 || len(trace.Got) != 2 || trace.Want[0] != 244 || trace.Got[0] != 1 {
		t.Fatal(trace)
	}
	got, err := sim.Run(filepath.Join(dir, "reduced-seeded", "test.hex"), trace.Mailbox, trace.Commands)
	if err != nil || !bytes.Equal(got, []byte{1, 0}) {
		t.Fatal(got, err)
	}
}

func TestLiveReducedModels(t *testing.T) {
	var r reduction
	for i := range r.omit {
		r.omit[i] = true
	}
	r.samples = []byte{127, 0, 3, 255, 128, 6, 2}
	for name, gen := range families {
		t.Run(name, func(t *testing.T) {
			reduced := func(seed uint64, _ ...reduction) (string, batch) { return gen(seed, r) }
			if err := randomCase(reduced, t.TempDir(), 13, false, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}
