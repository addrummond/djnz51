package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// fileSet is confined to a single analysis pass. Locations are physical file
// names, never names substituted by #line. Repeated reads of a header in the
// same pass observe the same contents, even when the disk changes mid-pass.
type fileSet struct {
	open snapshot
	disk map[string]fileContent
}
type fileContent struct {
	text string
	err  error
}

func (s *fileSet) lookup(path string) fileContent {
	if doc, ok := s.open[path]; ok {
		return fileContent{text: doc.Text}
	}
	if file, ok := s.disk[path]; ok {
		return file
	}
	var data []byte
	info, e := os.Stat(path)
	if e == nil {
		switch {
		case info.IsDir():
			e = fs.ErrNotExist
		case !info.Mode().IsRegular():
			e = errors.New("expected regular file")
		case info.Size() > 32<<20:
			e = errors.New("analysis input exceeds 32 MiB")
		default:
			data, e = os.ReadFile(path)
		}
	}
	file := fileContent{text: string(data), err: e}
	s.disk[path] = file
	return file
}

// A caller records every attempted include candidate, including missing
// files in directories earlier in the search order. An unsaved new header
// can therefore override a previously successful lookup.
type dependencies map[string]fileContent

func (d dependencies) valid(s *fileSet) bool {
	for path, old := range d {
		now := s.lookup(path)
		if old.err == nil && now.err == nil && old.text == now.text {
			continue
		}
		if errors.Is(old.err, fs.ErrNotExist) && errors.Is(now.err, fs.ErrNotExist) {
			continue
		}
		return false
	}
	return true
}

type unitKey struct {
	root   string
	source string
	// Includes the full configuration text, so target changes invalidate the unit.
	config string
}
type cachedUnit[T any] struct {
	inputs dependencies
	value  T
}
type unitCache[T any] map[unitKey]cachedUnit[T]

// checkUnits builds its successor separately. Cancellation never commits a
// partially refreshed dependency graph. Removed sources drop out on success.
// The analysis callback must return immutable results and use read for all
// external source and include lookups.
func checkUnits[T any](ctx context.Context, open snapshot, keys []unitKey, prior unitCache[T], analyze func(context.Context, unitKey, func(string) ([]byte, error)) T) (unitCache[T], error) {
	files := fileSet{open: open, disk: make(map[string]fileContent)}
	next := make(unitCache[T], len(keys))
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if old, ok := prior[key]; ok && old.inputs.valid(&files) {
			next[key] = old
			continue
		}
		deps := make(dependencies)
		read := func(path string) ([]byte, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(key.root, path)
			}
			path = filepath.Clean(path)
			file := files.lookup(path)
			deps[path] = file
			if file.err != nil {
				return nil, file.err
			}
			return []byte(file.text), nil
		}
		value := analyze(ctx, key, read)
		next[key] = cachedUnit[T]{deps, value}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return next, nil
}

// Select the innermost root, matching path components rather than prefixes.
func workspaceRoot(roots []string, path string) string {
	var best string
	for _, root := range roots {
		rel, err := filepath.Rel(root, path)
		if err == nil && filepath.IsLocal(rel) && len(root) > len(best) {
			best = root
		}
	}
	return best
}
