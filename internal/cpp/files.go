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

// Only the lexical definition is shared. Each unit still checks its own
// redefinitions and expands replacement tokens in its current environment.
// Limit retention across batches of unrelated headers.
type macroCache struct {
	defs sync.Map // complete directive text -> immutable *macro
	used atomic.Int64
}

const macroBudget = 8 << 20

// ProcessFiles preprocesses independent translation units at one timestamp.
// Commit diagnostics and listing metadata in command-line order. A bounded
// batch limits the number of simultaneous copies of large shared headers.
func ProcessFiles(paths, includes, defines []string, sources *Sources, skipped map[string][]int) ([][]byte, error) {
	return processFiles(paths, includes, defines, sources, skipped, os.Stderr, min(runtime.GOMAXPROCS(0), 8))
}

func processFiles(paths, includes, defines []string, sources *Sources, skipped map[string][]int, warnings io.Writer, workers int) ([][]byte, error) {
	stamp := time.Now()
	var definitions *macroCache
	if len(paths) > 1 {
		definitions = new(macroCache)
	}
	data := make([][]byte, len(paths))
	if workers <= 1 || len(paths) <= 1 {
		for j, path := range paths {
			b, err := processUnit(path, includes, defines, nil, sources, skipped, stamp, warnings, definitions)
			if err != nil {
				return nil, err
			}
			data[j] = b
		}
		return data, nil
	}
	type result struct {
		files    *Sources
		skipped  map[string][]int
		warnings bytes.Buffer
		err      error
	}
	for start := 0; start < len(paths); start += workers {
		batch := make([]result, min(workers, len(paths)-start))
		var wg sync.WaitGroup
		for i := range batch {
			r := &batch[i]
			if sources != nil {
				r.files = new(Sources)
			}
			if skipped != nil {
				r.skipped = make(map[string][]int)
			}
			run := func() {
				j := start + i
				data[j], r.err = processUnit(paths[j], includes, defines, nil, r.files, r.skipped, stamp, &r.warnings, definitions)
			}
			if i == len(batch)-1 {
				run()
			} else {
				wg.Go(run)
			}
		}
		wg.Wait()
		for i := range batch {
			r := &batch[i]
			r.warnings.WriteTo(warnings)
			if r.err != nil {
				return nil, r.err
			}
			if sources != nil {
				sources.merge(r.files)
			}
			if skipped != nil {
				path := paths[start+i]
				abs, _ := filepath.Abs(path)
				for name, lines := range r.skipped {
					skipped[name] = append(skipped[name], lines...)
				}
				// The initial file spelling aliases all its physical skipped lines.
				if path != abs && len(skipped[abs]) > 0 {
					skipped[path] = skipped[abs]
				}
			}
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
