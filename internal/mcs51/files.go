package mcs51

import (
	"sync"

	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

// ParseFiles preprocesses each translation unit with fresh macro state.
// All files participate in a single linkage and reachability analysis.
func ParseFiles(paths, includes, defines []string) (*ir.Program, error) {
	units, err := preprocess(paths, includes, defines, nil)
	if err != nil {
		return nil, err
	}
	return ir.ParseUnits(units)
}
func preprocess(paths, includes, defines []string, sources *cpp.Sources) ([]ir.Unit, error) {
	return preprocessWithSkipped(paths, includes, defines, sources, nil)
}
func preprocessWithSkipped(paths, includes, defines []string, sources *cpp.Sources, skipped map[string][]int) ([]ir.Unit, error) {
	src, err := cpp.ProcessFiles(paths, includes, defines, sources, skipped)
	if err != nil {
		return nil, err
	}
	units := make([]ir.Unit, len(paths))
	for j, path := range paths {
		units[j] = ir.Unit{Name: path, Source: src[j]}
	}
	return units, nil
}

func CompileFiles(paths, includes, defines []string, trial bool) (Output, error) {
	return CompileFilesWithOptions(paths, includes, defines, Options{Trial: trial})
}

type Options struct {
	skipped        map[string][]int
	InlineSeed     *uint64
	C2D            C2DMode     `json:",omitempty"`
	Semihosting    int         `json:",omitempty"` // Output capacity in bytes, or zero to disable.
	FastSwitch     bool        `json:",omitempty"`
	Threads        int         `json:",omitempty"`
	RecursionStack int         `json:",omitempty"`
	Stats          *BuildStats `json:"-"`
	Target         target.Profile
	// Listing receives row origins without changing the image cache key.
	Listing       *SourceListing `json:"-"`
	SpeedLimit    *int           `json:",omitempty"`
	Profile       *SpeedProfile  `json:",omitempty"`
	Trial         bool
	Interrupts    map[int]string
	IRQPriorities map[int]int `json:",omitempty"`
}

func CompileFilesWithOptions(paths, includes, defines []string, opts Options) (Output, error) {
	out, err := MeasureFilesWithOptions(paths, includes, defines, opts)
	if err == nil {
		err = out.CheckFlash()
	}
	if err != nil {
		return Output{}, err
	}
	return out, nil
}

// MeasureFilesWithOptions generates a reportable image even if it exceeds
// target flash. Write and CompileFilesWithOptions enforce deployment limits.
func MeasureFilesWithOptions(paths, includes, defines []string, opts Options) (Output, error) {
	var sources *cpp.Sources
	if opts.Listing != nil {
		sources = new(cpp.Sources)
		opts.Listing.Sources = sources
	}
	var stop func()
	if opts.Stats != nil {
		stop = opts.Stats.preprocess.measure()
	}
	defines = append(opts.Target.Defines(), defines...)
	if opts.C2D != C2DOff {
		defines = append(defines, "__DJNZ51_C2D=1")
	}
	if opts.Semihosting != 0 {
		defines = append(defines, "__DJNZ51_SEMIHOSTING=1")
	}
	if opts.Threads != 0 {
		defines = append(defines, opts.threadDefines()...)
	}
	// Hash the compiler for the cache namespace while preprocessing.
	// Join on errors too, before the caller can change the environment.
	var cacheReady sync.WaitGroup
	if len(paths) > 1 {
		cacheReady.Go(func() { defaultCache() })
	}
	opts.skipped = map[string][]int{}
	units, err := preprocessWithSkipped(paths, includes, defines, sources, opts.skipped)
	if stop != nil {
		stop()
	}
	cacheReady.Wait()
	if err != nil {
		return Output{}, err
	}
	return MeasureUnitsWithOptions(units, opts)
}

// CompilePlaced is the benchmark entry point for controlled placement
// experiments. Normal builds infer all memory spaces from the program.
func CompilePlaced(paths, includes, defines []string, trial bool, fixed map[string]string) (Output, error) {
	units, err := preprocess(paths, includes, defines, nil)
	if err != nil {
		return Output{}, err
	}
	p, err := ir.ParseUnitsWithModel(units, nil, ir.MemoryModel{KeepRAM: fixed})
	if err != nil {
		return Output{}, err
	}
	return compilePlaced(p, trial, fixed)
}

// MeasureUnits generates a whole image for size analysis even when the
// application exceeds device flash. Call CheckFlash before deployment.
func MeasureUnits(units []ir.Unit) (Output, error) {
	return MeasureUnitsWithListing(units, nil)
}

func MeasureUnitsWithListing(units []ir.Unit, listing *SourceListing) (Output, error) {
	return MeasureUnitsWithOptions(units, Options{Listing: listing})
}

func MeasureUnitsWithOptions(units []ir.Unit, opts Options) (Output, error) {
	return defaultCache().measure(units, opts)
}
