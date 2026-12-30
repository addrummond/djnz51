package bench

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/sim"
)

func score(size, reference int) string {
	if reference <= 0 {
		return "unscored"
	}
	if 100*size > 105*reference {
		return "over-budget"
	}
	return "passing"
}

// Locate the mailbox from the generated symbols. Only the benchmark driver
// knows that reading command starts a transaction or that finish spins.
func compiledMailbox(p *ir.Program, m mcs51.Map) (sim.Mailbox, error) {
	var box sim.Mailbox
	for _, field := range []struct {
		name string
		addr *uint16
	}{{"command", &box.Command}, {"sample", &box.Sample}, {"response", &box.Response}} {
		addr, ok := m.Data[field.name]
		if !ok || addr < 0 || addr > 0x7f {
			return box, fmt.Errorf("mailbox field %s is outside direct RAM", field.name)
		}
		*field.addr = uint16(addr)
	}
	for _, f := range p.Funcs {
		if f.Name == "main" {
			for pc, i := range f.Code {
				addr := uint16(m.Code[fmt.Sprintf("main.%d", pc)])
				if i.Op == ir.OpLoad && i.Name == "command" {
					box.Ready = addr
				}
				if i.Op == ir.OpJmp && i.Target == pc {
					box.Done = addr
				}
			}
		}
	}
	if box.Ready == 0 || box.Done == 0 {
		return box, fmt.Errorf("missing benchmark markers")
	}
	return box, nil
}

func checkOutput(w workload, program *ir.Program, out mcs51.Output, path string) error {
	if err := out.Write(path); err != nil {
		return err
	}
	box, err := compiledMailbox(program, out.Map)
	if err != nil {
		return err
	}
	if err = check(path, box, w); err != nil {
		return fmt.Errorf("incorrect (%s): %w", path, err)
	}
	return nil
}

func Compare(name string) error { return compare(name, false) }

// Release enforces the per-image ceiling even when experimental comparisons
// are allowed to finish over budget.
func Release() error {
	names := []string{debounce.name, pixels.name, sampling.name, format.name, combined.name}
	for _, name := range names {
		if err := compare(name, true); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}
func compare(name string, strict bool) error {
	w, err := findWorkload(name)
	if err != nil {
		return err
	}
	src, err := readInputs(w)
	if err != nil {
		return err
	}
	program, err := mcs51.ParseFiles(w.units, w.includes, nil)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(root, "djnz51-")
	if err != nil {
		return err
	}
	var size int
	var sizes []int
	for _, trial := range []bool{false, true} {
		name := "normal"
		if trial {
			name = "trial"
		}
		out, e := mcs51.CompileFiles(w.units, w.includes, nil, trial)
		if e != nil {
			return e
		}
		path := filepath.Join(dir, name+".hex")
		if e = checkOutput(w, program, out, path); e != nil {
			return e
		}
		size = len(out.Image)
		sizes = append(sizes, size)
		if strict && w.name == sampling.name {
			// Keep the reference C source identical across compilers.
			annotated := *program
			annotated.Funcs = append([]ir.Func(nil), program.Funcs...)
			for i, f := range annotated.Funcs {
				if f.Name == "process_reading" || strings.HasSuffix(f.Name, ".process_reading") {
					annotated.Funcs[i].Hot = 2
				}
			}
			fast, err := mcs51.CompileProbe(&annotated, name, nil)
			if err != nil {
				return err
			}
			if err = checkOutput(w, program, fast, filepath.Join(dir, name+"-hot.hex")); err != nil {
				return err
			}
			report := fast.Map.Speed
			if report == nil || len(report.Sites) == 0 || report.DefaultBytes != size {
				return fmt.Errorf("missing or inconsistent speed selection: %+v", report)
			}
			for _, site := range report.Sites {
				if site.CycleDelta >= 0 {
					return fmt.Errorf("no speed improvement: %+v", site)
				}
				fmt.Printf("%s hot %s at %#04x: %d bytes (%+d), %d -> %d estimated cycles per shift, trace passed\n", name, report.Function, site.Address, len(fast.Image), report.ByteDelta, site.DefaultCycles, site.Cycles)
			}
			sizes = append(sizes, len(fast.Image))
		}
		fmt.Printf("%s: %d bytes, RAM %d + stack %d, trace passed (%s)\n", name, size, out.Map.RAM, out.Map.Stack, path)
	}
	ref := os.Getenv("DJNZ51_REFERENCE")
	if ref == "" {
		b, e := os.ReadFile(w.selected())
		if e != nil || len(b) == 0 {
			return fmt.Errorf("unscored: run djnz51 bench reference %s or set DJNZ51_REFERENCE", w.name)
		}
		ref = string(b)
	}
	m, err := load(ref, src)
	if err != nil {
		return fmt.Errorf("unscored: %w", err)
	}
	delta := size - m.Bytes
	fmt.Printf("%s: C51 %d, djnz51 %d, %+d bytes (%+.1f%%), %s\n", w.name, m.Bytes, size, delta, 100*float64(delta)/float64(m.Bytes), score(size, m.Bytes))
	if strict {
		for _, n := range sizes {
			if score(n, m.Bytes) != "passing" {
				return fmt.Errorf("size gate failed: %d bytes vs %d reference bytes", n, m.Bytes)
			}
		}
	}
	return nil
}

// Placement compares identical sampling inputs under automatic allocation
// and fixed placements of the buffer. Use the trial origin for all four images.
func Placement(name string) error {
	if name != sampling.name {
		return fmt.Errorf("no placement experiment for %q", name)
	}
	w := sampling
	program, err := mcs51.ParseFiles(w.units, w.includes, nil)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(root, "placement-sampling-")
	if err != nil {
		return err
	}
	var autoSize int
	for _, label := range []string{"auto", "DATA", "IDATA", "XDATA"} {
		var fixed map[string]string
		if label != "auto" {
			fixed = map[string]string{"adcbuf": label}
		}
		out, err := mcs51.CompilePlaced(w.units, w.includes, nil, true, fixed)
		if err != nil {
			return fmt.Errorf("%s build: %w", label, err)
		}
		loc, ok := out.Map.Placement.Locations["adcbuf"]
		if !ok || fixed != nil && loc.Space.String() != label {
			return fmt.Errorf("%s build placed adcbuf at %+v", label, loc)
		}
		path := filepath.Join(dir, label+".hex")
		if err = checkOutput(w, program, out, path); err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		size := len(out.Image)
		if label == "auto" {
			autoSize = size
		}
		fmt.Printf("%s: %d bytes (%+d vs auto), adcbuf %s:%04X, direct RAM %d + stack %d, placement cost %d, trace passed (%s)\n",
			label, size, size-autoSize, loc.Space, loc.Address, out.Map.RAM, out.Map.Stack, out.Map.Placement.Cost, path)
	}
	return nil
}
