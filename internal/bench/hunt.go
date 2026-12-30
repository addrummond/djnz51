package bench

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"time"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/sim"
	"github.com/addrummond/djnz51/internal/target"
)

type Hunt struct {
	Family, Target, Mode, Dir, Parent string
	Seed                              uint64
}

var kernels = map[string]func(Genes, bool) kernel{"table": tableKernel, "rows": rowKernel, "live": liveKernel, "cells": aliasKernel}

func (h Hunt) choose() (Genes, error) {
	g := genes(h.Seed)
	if h.Parent != "" {
		buf, err := hex.DecodeString(h.Parent)
		if err != nil || len(buf) != 9 {
			return g, fmt.Errorf("invalid parent")
		}
		r := rand.New(rand.NewPCG(h.Seed, 81))
		for n := 1 + r.IntN(3); n > 0; n-- {
			buf[r.IntN(len(buf))] ^= byte(1 + r.IntN(255))
		}
		g.Shape, g.Salt, g.Mask = buf[0], buf[1], buf[2]
		copy(g.Steps[:], buf[3:])
	}
	return g, nil
}

type outcome struct {
	Source           string
	Flash, Responses int
	SimNS            int64
}

func saveJSON(dir, name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), data, 0600)
}
func (h Hunt) Run() error {
	makeKernel := kernels[h.Family]
	if makeKernel == nil {
		return fmt.Errorf("unknown family %q", h.Family)
	}
	t, err := target.Parse(h.Target)
	if err != nil {
		return err
	}
	g, err := h.choose()
	if err != nil {
		return err
	}
	if err = os.Mkdir(h.Dir, 0700); err != nil {
		return err
	}
	if err = saveJSON(h.Dir, "case.json", h); err != nil {
		return err
	}
	samples := make([]byte, 256)
	for i := range samples {
		samples[i] = byte(i)
	}
	results := struct {
		Genes    string
		Features map[string]bool
		Builds   [2]outcome
	}{Genes: hex.EncodeToString(append([]byte{g.Shape, g.Salt, g.Mask}, g.Steps[:]...)), Features: map[string]bool{}}
	defer func() { json.NewEncoder(os.Stdout).Encode(results) }()
	var base []byte
	for i := range results.Builds {
		k := makeKernel(g, i == 1)
		b := k.trace(samples)
		if i == 0 {
			base = b.Want
		} else if !bytes.Equal(base, b.Want) {
			return fmt.Errorf("inconsistent generator")
		}
		dir := filepath.Join(h.Dir, fmt.Sprint(i))
		if err = os.Mkdir(dir, 0700); err != nil {
			return err
		}
		if err = executeProbe(dir, t, h.Mode, k, b, &results.Builds[i], results.Features); err != nil {
			var mismatch *traceMismatch
			if errors.As(err, &mismatch) {
				failure := err
				input := []byte{mismatch.command.Sample}
				deadline := time.Now().Add(5 * time.Second)
				best := reduceGenes(g, func(candidate Genes) bool {
					if time.Now().After(deadline) {
						return false
					}
					scratch, e := os.MkdirTemp(h.Dir, "reduce-")
					if e != nil {
						return false
					}
					defer os.RemoveAll(scratch)
					kernel := makeKernel(candidate, i == 1)
					e = executeProbe(scratch, t, h.Mode, kernel, kernel.trace(input), new(outcome), map[string]bool{})
					var actual *traceMismatch
					return errors.As(e, &actual) && actual.command == mismatch.command && actual.got == mismatch.got && actual.want == mismatch.want
				})
				reduced := filepath.Join(h.Dir, "reduced")
				if e := os.Mkdir(reduced, 0700); e == nil {
					kernel := makeKernel(best, i == 1)
					e = executeProbe(reduced, t, h.Mode, kernel, kernel.trace(input), new(outcome), map[string]bool{})
					_ = saveJSON(reduced, "replay.json", struct {
						Genes   Genes
						Input   byte
						Failure string
					}{best, input[0], fmt.Sprint(e)})
				}
				err = failure
			}
			return fmt.Errorf("variant %d: %w", i, err)
		}
	}
	return nil
}

func executeProbe(dir string, t target.Profile, mode string, k kernel, b batch, result *outcome, features map[string]bool) error {
	units := []ir.Unit{{Name: "test.c", Source: []byte(probeDriver)}, {Name: "probe.c", Source: []byte(k.source)}}
	result.Source = fmt.Sprintf("%x", sha256.Sum256([]byte(k.source)))
	for _, u := range units {
		if err := os.WriteFile(filepath.Join(dir, u.Name), []byte(u.Source), 0600); err != nil {
			return err
		}
	}
	if err := saveJSON(dir, "trace.json", b); err != nil {
		return err
	}
	p, err := ir.ParseUnitsWithModel(units, nil, ir.MemoryModel{FarPointers: t.FarPointers(), XDATABytes: t.AllocatableXDATA()})
	if err != nil {
		return err
	}
	for _, f := range p.Funcs {
		if f.Name == "main" {
			continue
		}
		for i, v := range f.Code {
			if i > 0 {
				features[fmt.Sprintf("%v/%v", f.Code[i-1].Op, v.Op)] = true
			}
		}
	}
	var out mcs51.Output
	if mode == "normal" || mode == "trial" {
		out, err = mcs51.MeasureUnitsWithOptions(units, mcs51.Options{Target: t, Trial: mode == "trial"})
	} else {
		out, err = mcs51.ProbeCandidate(p, t, mode)
	}
	if err != nil {
		return err
	}
	result.Flash = len(out.Image)
	path := filepath.Join(dir, "image.hex")
	if err = out.Write(path); err != nil {
		return err
	}
	box, err := compiledMailbox(p, out.Map)
	if err != nil {
		return err
	}
	start := time.Now()
	got, err := sim.Run(path, box, b.Commands)
	result.SimNS = time.Since(start).Nanoseconds()
	result.Responses = len(got)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, b.Want) {
		if err = saveJSON(dir, "got.json", got); err != nil {
			return err
		}
		if err = saveJSON(dir, "ir.json", p); err != nil {
			return err
		}
		for i := range min(len(got), len(b.Want)) {
			if got[i] != b.Want[i] {
				return &traceMismatch{i, b.Commands[i], got[i], b.Want[i]}
			}
		}
		return fmt.Errorf("incorrect trace length")
	}
	return nil
}
