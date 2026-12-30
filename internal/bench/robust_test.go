package bench

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/sim"
)

// Keep source and observations alongside the recipe. Replay does not
// require the generator to make the same decisions in a later revision.
type scenario struct {
	ReverseSlots                                 bool
	Revision, Generator, Family, Target, Dialect string
	Seed                                         uint64
	Form, Binding, Placement, Pattern            int
	Reverse                                      bool
	Driver, Mix                                  string
	Trace                                        batch
}

var spaces = [...]string{"normal", "DATA", "IDATA", "XDATA"}

func subSeed(seed uint64, name string) uint64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "%d/%s", seed, name)
	return h.Sum64()
}

func (s scenario) generate(r reduction) scenario {
	s.Mix, s.Trace = families[s.Family](s.Seed, r)
	// The driver computes i in [0,3] before either access. There are no
	// index side effects, and both operands of the call are unsigned.
	access := [...]string{"history[i]", "i[history]", "*(history+i)", "*(&history[i])"}[s.Form]
	// Both constants are represented exactly as unsigned words. The
	// runtime versions are initialized by startup and read once each.
	x, y := "257u", "0u"
	if s.Binding&1 != 0 {
		x = "factor"
	}
	if s.Binding&2 != 0 {
		y = "bias"
	}
	s.Driver = program("driver", "ACCESS "+access, "INPUT (x * "+x+" + "+y+")")
	return s
}

func (s scenario) compile() (mcs51.Output, sim.Mailbox, error) {
	units := []ir.Unit{{Name: "test.c", Source: []byte(s.Driver)}, {Name: "mix.c", Source: []byte(s.Mix)}}
	if s.Reverse {
		slices.Reverse(units)
	}
	var box sim.Mailbox
	for i, u := range units {
		data, err := cpp.ProcessSource(u.Name, u.Source, nil, nil)
		if err != nil {
			return mcs51.Output{}, box, fmt.Errorf("preprocess: %w", err)
		}
		units[i].Source = data
	}
	p, err := ir.ParseUnits(units)
	if err != nil {
		return mcs51.Output{}, box, fmt.Errorf("frontend: %w", err)
	}
	mode := spaces[s.Placement]
	var fixed map[string]string
	if s.Placement != 0 {
		fixed = map[string]string{"history": mode, "result": mode}
	}
	if s.ReverseSlots {
		mode = "reverse"
	}
	out, err := mcs51.CompileProbe(p, mode, fixed)
	if err != nil {
		return out, box, fmt.Errorf("backend: %w", err)
	}
	for object, space := range fixed {
		if loc := out.Map.Locations[object]; fmt.Sprint(loc.Space) != space {
			return out, box, fmt.Errorf("placement of %s: got %v want %s", object, loc, space)
		}
	}
	box, err = compiledMailbox(p, out.Map)
	return out, box, err
}

func (s scenario) run(out mcs51.Output, box sim.Mailbox) ([]byte, error) {
	c := &emu.CPU{Target: out.Map.Target}
	for a, v := range out.Image {
		c.Code[a] = v
	}
	rng := rand.New(rand.NewPCG(subSeed(s.Seed, "RAM"), 51))
	for _, mem := range [][]byte{c.IRAM[:], c.XRAM[:]} {
		for i := range mem {
			switch s.Pattern {
			case 0:
				mem[i] = 0
			case 1:
				mem[i] = 255
			case 2:
				mem[i] = []byte{0x55, 0xaa}[i&1]
			case 3:
				mem[i] = byte(rng.Uint32())
			}
		}
	}
	c.Reset()
	base := max(out.Map.RAM, out.Map.StackBase)
	limit := base + out.Map.Stack
	guard := c.IRAM[255]
	peak := 0
	balanced := true
	got, err := sim.RunPrepared(c, box, s.Trace.Commands, func() {
		sp := int(c.SFR[1])
		peak = max(peak, sp)
		if c.PC == box.Ready && sp != base-1 {
			balanced = false
		}
	})
	if err != nil {
		return got, fmt.Errorf("simulator: %w", err)
	}
	if peak >= limit || !balanced || max(limit, out.Map.Placement.IndirectEnd) <= 255 && c.IRAM[255] != guard {
		return got, fmt.Errorf("stack base=%d limit=%d peak=%d balanced=%v guard=%x/%x", base, limit, peak, balanced, c.IRAM[255], guard)
	}
	return got, nil
}

func (s scenario) mismatch(got []byte) *traceMismatch {
	for i, v := range got {
		if v != s.Trace.Want[i] {
			return &traceMismatch{i, s.Trace.Commands[i], v, s.Trace.Want[i]}
		}
	}
	return nil
}

func replayCandidate(c scenario) ([]byte, error) {
	out, box, err := c.compile()
	if err != nil {
		return nil, err
	}
	return c.run(out, box)
}

func (s scenario) reduce(e *traceMismatch, replay func(scenario) ([]byte, error)) scenario {
	deadline := time.Now().Add(15 * time.Second)
	try := func(c scenario) ([]byte, error) {
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("reduction deadline")
		}
		return replay(c)
	}
	for i := range 6 {
		a := s
		switch i {
		case 0:
			a.Form = 0
		case 1:
			a.Binding = 0
		case 2:
			a.Reverse = false
		case 3:
			a.Placement = 0
		case 4:
			a.Pattern = 0
		case 5:
			a.ReverseSlots = false
		}
		a = a.generate(reduction{})
		if got, err := try(a); err == nil {
			if m := a.mismatch(got); m != nil && *m == *e {
				s = a
			}
		}
	}
	r, err := minimize(families[s.Family], s.Seed, e, func(code string, b batch) ([]byte, error) {
		a := s
		a.Mix, a.Trace = code, b
		return try(a)
	})
	if err == nil {
		return s.generate(r)
	}
	return s
}

func recordCase(t *testing.T, path string, x any) {
	t.Helper()
	b, err := json.MarshalIndent(x, "", "  ")
	if err == nil {
		err = os.WriteFile(path, b, 0600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func exercise(t *testing.T, s scenario, dir string) [32]byte {
	t.Helper()
	recordCase(t, filepath.Join(dir, "case.json"), s)
	out, box, err := s.compile()
	if err != nil {
		recordCase(t, filepath.Join(dir, "failure.json"), err.Error())
		t.Fatal(err)
	}
	image, err := out.Image.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.run(out, box)
	if err == nil && bytes.Equal(got, s.Trace.Want) {
		return sha256.Sum256(image)
	}
	if writeErr := out.Write(filepath.Join(dir, "test.hex")); writeErr != nil {
		t.Error(writeErr)
	}
	recordCase(t, filepath.Join(dir, "actual.json"), got)
	if err != nil {
		recordCase(t, filepath.Join(dir, "failure.json"), err.Error())
		t.Fatal(err)
	}
	e := s.mismatch(got)
	if e == nil {
		t.Fatal("incorrect result length")
	}
	recordCase(t, filepath.Join(dir, "failure.json"), e.Error())
	t.Errorf("wrong result: %v", e)
	if os.Getenv("DJNZ51_REPLAY") == "" {
		recordCase(t, filepath.Join(dir, "reduced.json"), s.reduce(e, replayCandidate))
	}
	return [32]byte{}
}

func TestRobustReplay(t *testing.T) {
	path := os.Getenv("DJNZ51_REPLAY")
	if path == "" {
		t.Skip("select a recorded case")
	}
	var s scenario
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	n := len(s.Trace.Want)
	if s.Target != "classic" || s.Dialect != "C11" ||
		s.Placement < 0 || s.Placement >= len(spaces) || s.Pattern < 0 || s.Pattern > 3 ||
		n == 0 || n > 64 || n%2 != 0 || len(s.Trace.Commands) != n+1 || s.Trace.Commands[n].Command != sim.Finish {
		t.Fatal("invalid replay parameters")
	}
	for i, cmd := range s.Trace.Commands[:n] {
		if cmd.Command != byte(i%2+1) {
			t.Fatalf("invalid replay transaction %d", i)
		}
	}
	exercise(t, s, t.TempDir())
}

func TestRobustRepeatability(t *testing.T) {
	// Each spelling must reach both the history read and the write.
	for form, access := range []string{"history[i]", "i[history]", "*(history+i)", "*(&history[i])"} {
		s := scenario{Family: "pressure", Seed: 19, Form: form, Binding: 3}.generate(reduction{})
		data, err := cpp.ProcessSource("test.c", []byte(s.Driver), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Count(data, []byte(access)) != 2 || !bytes.Contains(data, []byte("x * factor + bias")) {
			t.Fatalf("driver form %d: %s", form, data)
		}
	}
	a := matrixCase("pressure", 19, 7)
	b := matrixCase("pressure", 19, 7)
	if a.Driver != b.Driver || a.Mix != b.Mix || !slices.Equal(a.Trace.Commands, b.Trace.Commands) || !bytes.Equal(a.Trace.Want, b.Trace.Want) {
		t.Fatal("generator diverged")
	}
	for _, s := range []scenario{a, b} {
		t.Run("concurrent", func(t *testing.T) {
			t.Parallel()
			got, err := replayCandidate(s)
			if err != nil || !bytes.Equal(got, a.Trace.Want) {
				t.Fatalf("concurrent replay: %v, got %x", err, got)
			}
		})
	}
}

func TestRobustReduction(t *testing.T) {
	// Inject a wrong high byte on the first sample 3. None of the
	// preceding samples access its history slot, so all can be dropped.
	s := matrixCase("pressure", 7, 7)
	replay := func(c scenario) ([]byte, error) {
		b := bytes.Clone(c.Trace.Want)
		for j, cmd := range c.Trace.Commands {
			if cmd.Sample == 3 && cmd.Command == 2 {
				b[j] ^= 1
				break
			}
		}
		return b, nil
	}
	got, _ := replay(s)
	mismatch := s.mismatch(got)
	if mismatch == nil {
		t.Fatal("injected high byte went unnoticed")
	}
	a := s.reduce(mismatch, replay)
	got, _ = replay(a)
	if !mismatch.matches(a.Trace, got) || len(got) != 2 || a.Pattern != 0 || a.Placement != 0 || a.Reverse || a.ReverseSlots || a.Binding != 0 || a.Form != 0 {
		t.Fatalf("failed to isolate bad high byte: %+v", a)
	}
}

func TestRobustSensitivity(t *testing.T) {
	s := matrixCase("pressure", 7, 7)
	s.Trace.Want[0] ^= 1
	path := filepath.Join(t.TempDir(), "case.json")
	recordCase(t, path, s)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRobustReplay$")
	cmd.Env = append(os.Environ(), "DJNZ51_REPLAY="+path)
	log, err := cmd.CombinedOutput()
	if err == nil || !bytes.Contains(log, []byte("wrong result: incorrect trace at transaction 1,")) {
		t.Fatalf("replay failed to detect mutation: %v %s", err, log)
	}
}

// Orthogonal array over GF(4). Any two columns cover all 16 pairs.
func matrixCase(family string, seed uint64, i int) scenario {
	x, y := i/4, i%4
	return scenario{
		Revision: os.Getenv("GITHUB_SHA"), Generator: "v1", Family: family,
		Target: "classic", Dialect: "C11", Seed: seed,
		Form: x, Binding: y, Placement: x ^ y, Pattern: x ^ []int{0, 2, 3, 1}[y],
		ReverseSlots: i%3 == 1, Reverse: i%2 != 0,
	}.generate(reduction{})
}

func TestRobustMatrix(t *testing.T) {
	seeds := []uint64{17}
	count := 2
	switch mode := os.Getenv("DJNZ51_MATRIX"); mode {
	case "":
	case "push":
		count = 8
	case "full":
		count = 16
		n, err := strconv.ParseUint(os.Getenv("DJNZ51_SEED"), 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		for len(seeds) < 5 {
			if n != 17 {
				seeds = append(seeds, n)
			}
			n++
		}
	default:
		t.Fatalf("invalid matrix %q", mode)
	}
	for _, family := range []string{"pressure", "alias", "mutation"} {
		t.Run(family, func(t *testing.T) {
			start := time.Now()
			executed, inputs, rewrites, failures := 0, 0, 0, 0
			pairs := map[[4]int]bool{}
			images := map[[32]byte]bool{}
			sources := map[string]bool{}
			defer func() {
				t.Logf("requested=%d executed=%d skipped=0 failures=%d rewrites=%d distinct sources=%d images=%d inputs=%d pairs=%d elapsed=%s", len(seeds)*count, executed, failures, rewrites, len(sources), len(images), inputs, len(pairs), time.Since(start))
			}()
			for _, seed := range seeds {
				for j := range count {
					// The first two rows include a rewritten, reversed-register IDATA case.
					i := (j * 7) % 16
					s := matrixCase(family, seed, i)

					name := fmt.Sprintf("%s-%d-%02d", family, seed, i)
					ok := t.Run(name, func(t *testing.T) {
						dir := t.TempDir()
						if root := os.Getenv("DJNZ51_ARTIFACTS"); root != "" {
							dir = filepath.Join(root, name)
							if err := os.MkdirAll(dir, 0700); err != nil {
								t.Fatal(err)
							}
						}
						executed++
						image := exercise(t, s, dir)
						if t.Failed() {
							return
						}
						images[image] = true
						sources[s.Driver+s.Mix] = true
						inputs += len(s.Trace.Want) / 2
						if s.Form != 0 {
							rewrites++
						}
						features := []int{s.Form, s.Binding, s.Placement, s.Pattern}
						for a, v := range features {
							for b := a + 1; b < len(features); b++ {
								pairs[[4]int{a, b, v, features[b]}] = true
							}
						}
					})
					if !ok {
						failures++
						t.FailNow()
					}
				}
			}
			if executed != len(seeds)*count || len(sources) != executed || len(images) < 2 || count == 16 && len(pairs) != 96 {
				t.Fatal("incomplete or degenerate matrix")
			}
		})
	}
}

func TestRobustReset(t *testing.T) {
	s := matrixCase("pressure", 19, 7)
	out, box, err := s.compile()
	if err != nil {
		t.Fatal(err)
	}
	for pattern := range 4 {
		t.Run(strconv.Itoa(pattern), func(t *testing.T) {
			t.Parallel()
			test := s
			test.Pattern = pattern
			got, err := test.run(out, box)
			if err != nil || !bytes.Equal(got, test.Trace.Want) {
				t.Fatalf("pattern %d: %v %x", pattern, err, got)
			}
		})
	}
}
