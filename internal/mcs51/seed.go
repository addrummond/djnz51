package mcs51

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"slices"
)

// A seed belongs to the source files, independent of input order, target,
// compiler version and source edits. Keep preferences outside image eviction.
func seedProject(paths []string) (buildCache, digest) {
	dir := cacheDir()
	if dir == "" || len(paths) == 0 {
		return buildCache{}, digest{}
	}
	names := make([]string, len(paths))
	for i, path := range paths {
		name, err := filepath.Abs(path)
		if err != nil {
			return buildCache{}, digest{}
		}
		names[i] = name
	}
	slices.Sort(names)
	h := sha256.New()
	for _, name := range names {
		h.Write([]byte(name))
		h.Write([]byte{0})
	}
	return buildCache{dir: filepath.Join(dir, "inline-seeds")}, digest(h.Sum(nil))
}

func CachedInlineSeed(paths []string) (uint64, bool) {
	cache, key := seedProject(paths)
	var seed *uint64
	if cache.dir != "" && cache.read(key, &seed) && seed != nil && *seed != DefaultInlineSeed {
		return *seed, true
	}
	return DefaultInlineSeed, false
}

func RememberInlineSeed(paths []string, seed uint64) {
	cache, key := seedProject(paths)
	if cache.dir == "" {
		return
	}
	if seed == DefaultInlineSeed {
		_ = os.Remove(cache.path(key))
		return
	}
	cache.write(key, seed)
}
