package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Units are ordered with the mailbox entry unit first.
type workload struct {
	generated []batch
	name      string
	units     []string
	headers   []string
	includes  []string
}

// Stage the same fixed-width typedefs for C51 and include them in the
// reference hash. The header guards djnz51 extensions with __DJNZ51__.
const stdint = "internal/cpp/include/stdint.h"

var debounce = workload{name: "debounce", units: []string{"benchmarks/debounce.c"}, headers: []string{stdint}}
var sampling = workload{name: "sampling", units: []string{"benchmarks/sampling.c"}, headers: []string{stdint}}
var pixels = workload{
	name:     "pixels",
	units:    []string{"benchmarks/pixels/main.c", "benchmarks/pixels/pixels.c"},
	headers:  []string{stdint, "benchmarks/pixels/pixels.h"},
	includes: []string{"benchmarks/pixels"},
}

var format = workload{
	name:     "format",
	units:    []string{"benchmarks/format/main.c", "benchmarks/format/format.c"},
	headers:  []string{stdint, "benchmarks/format/format.h"},
	includes: []string{"benchmarks/format"},
}
var combined = workload{
	name:     "combined",
	units:    []string{"benchmarks/combined/main.c", "benchmarks/format/format.c", "benchmarks/pixels/pixels.c"},
	headers:  []string{stdint, "benchmarks/format/format.h", "benchmarks/pixels/pixels.h"},
	includes: []string{"benchmarks/format", "benchmarks/pixels"},
}

func findWorkload(name string) (workload, error) {
	switch name {
	case format.name:
		return format, nil
	case combined.name:
		return combined, nil
	case debounce.name:
		return debounce, nil
	case pixels.name:
		return pixels, nil
	case sampling.name:
		return sampling, nil
	default:
		return workload{}, fmt.Errorf("unknown benchmark %q", name)
	}
}

func (w workload) selected() string {
	if w.name == debounce.name {
		return filepath.Join(root, "selected")
	}
	return filepath.Join(root, "selected-"+w.name)
}

type sourceFile struct {
	Name string
	Data []byte
}

type inputs struct {
	workload
	files []sourceFile
}

func readInputs(w workload) (inputs, error) {
	src := inputs{workload: w}
	paths := append(append([]string(nil), w.units...), w.headers...)
	for i, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return inputs{}, err
		}
		name := filepath.Base(path)
		if i == 0 {
			name = "test.c" // The linker emits TEST.M51 for the entry module.
		}
		src.files = append(src.files, sourceFile{Name: name, Data: data})
	}
	return src, nil
}

func (s inputs) entry() []byte { return s.files[0].Data }

func (s inputs) sourceHash() string {
	// Keep existing single-file manifests verifiable. Multiple files need
	// boundaries and names as well as contents.
	if len(s.files) == 1 {
		return hash(s.entry())
	}
	data, _ := json.Marshal(s.files)
	return hash(data)
}
