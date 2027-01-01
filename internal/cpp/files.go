package cpp

import (
	"bytes"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// One ProcessFiles invocation shares header lookups and lexical macro
// definitions. Each unit checks redefinitions and expands tokens in its
// own environment. Limit retention across batches of unrelated headers.
type inputCache struct {
	paths sync.Map // candidate path -> absolute path, empty for a missing file or directory
	defs  sync.Map // complete directive text -> immutable *macro
	used  atomic.Int64
}

const inputBudget = 8 << 20

// ProcessFiles preprocesses independent translation units at one timestamp.
// Commit diagnostics and listing metadata in command-line order. A bounded
// window limits the number of simultaneous copies of large shared headers.
func ProcessFiles(paths, includes, defines []string, sources *Sources, skipped map[string][]int) ([][]byte, error) {
	return processFiles(paths, includes, defines, sources, skipped, os.Stderr, min(runtime.GOMAXPROCS(0), 8))
}

func processFiles(paths, includes, defines []string, sources *Sources, skipped map[string][]int, warnings io.Writer, workers int) ([][]byte, error) {
	stamp := time.Now()
	var shared *inputCache
	if len(paths) > 1 {
		shared = new(inputCache)
	}
	data := make([][]byte, len(paths))
	if workers <= 1 || len(paths) <= 1 {
		for j, path := range paths {
			b, err := processUnit(path, includes, defines, nil, sources, skipped, stamp, warnings, shared)
			if err != nil {
				return nil, err
			}
			data[j] = b
		}
		return data, nil
	}
	type result struct {
		done     chan struct{}
		files    *Sources
		skipped  map[string][]int
		warnings bytes.Buffer
		err      error
	}
	// Keep at most one pending unit per slot. Once the oldest result is
	// ready, its slot can start another file while later units finish.
	window := make([]result, min(workers, len(paths)))
	var wg sync.WaitGroup
	defer wg.Wait()
	start := func(j int) {
		r := &window[j%len(window)]
		*r = result{done: make(chan struct{})}
		wg.Go(func() {
			defer close(r.done)
			if sources != nil {
				r.files = new(Sources)
			}
			if skipped != nil {
				r.skipped = make(map[string][]int)
			}
			data[j], r.err = processUnit(paths[j], includes, defines, nil, r.files, r.skipped, stamp, &r.warnings, shared)
		})
	}
	for j := range window {
		start(j)
	}
	for j, path := range paths {
		r := &window[j%len(window)]
		<-r.done
		r.warnings.WriteTo(warnings)
		if r.err != nil {
			return nil, r.err
		}
		if sources != nil {
			sources.merge(r.files)
		}
		if skipped != nil {
			abs, _ := filepath.Abs(path)
			for name, lines := range r.skipped {
				skipped[name] = append(skipped[name], lines...)
			}
			// The initial file spelling aliases all its physical skipped lines.
			if path != abs && len(skipped[abs]) > 0 {
				skipped[path] = skipped[abs]
			}
		}
		if next := j + len(window); next < len(paths) {
			start(next)
		}
	}
	return data, nil
}

// Merge the same conflict rules as processFile and recordConstants.
// Distinct physical lines or macro spellings cancel at a shared location.
func (s *Sources) merge(other *Sources) {
	if s.Files == nil {
		s.Files = other.Files
	} else {
		maps.Copy(s.Files, other.Files)
	}
	if s.remap == nil {
		s.remap = other.remap
	} else {
		for k, v := range other.remap {
			if prev, ok := s.remap[k]; ok && prev != v {
				v = position{}
			}
			s.remap[k] = v
		}
	}
	if s.constants == nil {
		s.constants = other.constants
		return
	}
	for k, values := range other.constants {
		line := s.constants[k]
		if line == nil {
			s.constants[k] = values
			continue
		}
		for b, name := range values {
			if prev, ok := line[b]; ok && prev != name {
				name = ""
			}
			line[b] = name
		}
	}
}
