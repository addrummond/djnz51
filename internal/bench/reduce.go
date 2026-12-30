package bench

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/sim"
)

// Only reduce wrong answers. Compile errors, timeouts and missing tools
// are not evidence of a reproducible arithmetic failure.
type traceMismatch struct {
	index     int
	command   sim.Command
	got, want byte
}

func (e *traceMismatch) Error() string {
	return fmt.Sprintf("incorrect trace at transaction %d, command %d sample %d: got %d, want %d", e.index+1, e.command.Command, e.command.Sample, e.got, e.want)
}

const mutationSteps = 12

type reduction struct {
	samples []byte
	omit    [mutationSteps]bool
}

// Each generator makes all its random choices before applying edits.
// Replace the C operation and its independent Go model together.
func simplifyOperations(opts []reduction, ops ...*operation) {
	if len(opts) == 0 {
		return
	}
	for i, op := range ops {
		if opts[0].omit[i] {
			*op = operation{"x", func(x, y uint16) uint16 { return x }}
		}
	}
}

func (e *traceMismatch) matches(b batch, got []byte) bool {
	// Retain the same first erroneous byte at the last sample. All
	// preceding responses must agree with the regenerated Go trace.
	i := len(b.Want) - 2 + e.index%2
	return i >= 0 && len(b.Want) == len(got) && b.Commands[i] == e.command &&
		got[i] == e.got && b.Want[i] == e.want && bytes.Equal(got[:i], b.Want[:i])
}

// Keep the failing sample fixed and remove chunks of earlier samples,
// largest first. Every trial regenerates history from reset, including
// writes through aliased pointers. Bound simulator work per variant.
func minimize(gen generator, seed uint64, e *traceMismatch, replay func(string, batch) ([]byte, error)) (reduction, error) {
	src, b := gen(seed)
	var best reduction
	for i := 0; i <= e.index; i += 2 {
		best.samples = append(best.samples, b.Commands[i].Sample)
	}
	attempts := 0
	try := func(r reduction) bool {
		code, trace := gen(seed, r)
		attempts++
		got, err := replay(code, trace)
		return err == nil && e.matches(trace, got)
	}
	if !try(best) {
		return best, fmt.Errorf("mismatch did not reproduce from reset")
	}
	for step := len(best.samples) - 1; step > 0 && attempts < 33; step /= 2 {
		for i := 0; i+step < len(best.samples) && attempts < 33; {
			candidate := best
			candidate.samples = slices.Delete(slices.Clone(best.samples), i, i+step)
			if try(candidate) {
				best = candidate
			} else {
				i += step
			}
		}
	}
	for i := range best.omit {
		candidate := best
		candidate.omit[i] = true
		if code, _ := gen(seed, candidate); len(code) < len(src) && try(candidate) {
			best, src = candidate, code
		}
	}
	return best, nil
}

// Keep reduction artifacts separate from the original sources and images.
// Rebuild with exactly the failing optimization and placement policy.
func reduceFailure(original error, gen generator, dir string, seed uint64, name string) error {
	var mismatch *traceMismatch
	if !errors.As(original, &mismatch) {
		return original
	}
	dst := filepath.Join(dir, "reduced-"+name)
	if err := saveReduction(dst, gen, seed, name, mismatch); err != nil {
		return fmt.Errorf("%w (reduction failed: %v)", original, err)
	}
	return fmt.Errorf("%w (reproducer in %s)", original, dst)
}

func saveReduction(dir string, gen generator, seed uint64, name string, mismatch *traceMismatch) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	main := filepath.Join(dir, "test.c")
	if err := os.WriteFile(main, []byte(driver), 0600); err != nil {
		return err
	}
	mix := filepath.Join(dir, "mix.c")
	hex := filepath.Join(dir, "test.hex")
	var compiled string
	var box sim.Mailbox
	replay := func(src string, b batch) ([]byte, error) {
		if src != compiled {
			compiled = ""
			if err := os.WriteFile(mix, []byte(src), 0600); err != nil {
				return nil, err
			}
			p, err := mcs51.ParseFiles([]string{main, mix}, nil, nil)
			if err != nil {
				return nil, err
			}
			out, err := randomCompile(p, name, seed)
			if err != nil {
				return nil, err
			}
			box, err = compiledMailbox(p, out.Map)
			if err != nil {
				return nil, err
			}
			if err := out.Write(hex); err != nil {
				return nil, err
			}
			compiled = src
		}
		return sim.Run(hex, box, b.Commands)
	}
	best, err := minimize(gen, seed, mismatch, replay)
	if err != nil {
		return err
	}
	src, b := gen(seed, best)
	got, err := replay(src, b)
	if err != nil {
		return err
	}
	if !mismatch.matches(b, got) {
		return fmt.Errorf("final replay did not reproduce mismatch")
	}
	trace := struct {
		Mailbox   sim.Mailbox
		Commands  []sim.Command
		Want, Got []int
	}{Mailbox: box, Commands: b.Commands}
	for i, v := range got {
		trace.Want = append(trace.Want, int(b.Want[i]))
		trace.Got = append(trace.Got, int(v))
	}
	data, err := json.MarshalIndent(trace, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "trace.json"), append(data, '\n'), 0600)
}
