package mcs51

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/addrummond/djnz51/internal/ir"
)

// Cache entries are private to the user and disposable. Failure to read,
// verify or publish an entry must never prevent a build.
type buildCache struct {
	dir      string
	compiler digest
	stats    *BuildStats
}

// Include local changes and build flags even for unversioned developer builds.
var defaultCache = sync.OnceValue(func() buildCache {
	root, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(root) {
		return buildCache{}
	}
	path, err := os.Executable()
	if err != nil {
		return buildCache{}
	}
	f, err := os.Open(path)
	if err != nil {
		return buildCache{}
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return buildCache{}
	}
	return buildCache{filepath.Join(root, "djnz51", "v1"), digest(h.Sum(nil)), nil}
})

// The project key locates a bounded collection of previous ordering decisions.
// Each stored decision also requires its own layout or call graph match.
// The image key additionally commits to every preprocessed byte, in unit order.
func (c buildCache) keys(units []ir.Unit, opts Options) (project, image digest) {
	h := sha256.New()
	h.Write(c.compiler[:])
	add := func(b []byte) { h.Write(binary.AppendUvarint(nil, uint64(len(b)))); h.Write(b) }
	options, _ := json.Marshal(opts)
	add(options)
	for _, u := range units {
		add([]byte(u.Name))
	}
	project = digest(h.Sum(nil))
	h.Reset()
	h.Write(project[:])
	// An inactive statement and a comment can preprocess to identical bytes
	// but only the former explains an empty loop.
	if len(opts.skipped) > 0 {
		lines, _ := json.Marshal(opts.skipped)
		add(lines)
	}
	for _, u := range units {
		add(u.Source)
	}
	image = digest(h.Sum(nil))
	return
}

type savedSearch struct {
	Paths   []savedFact
	Scores  []savedScore
	Facts   []savedFact
	Orders  []savedOrder
	Layouts []savedLayout
}

type savedOrder struct {
	Key  digest
	Perm []byte
}

func (c buildCache) measure(units []ir.Unit, opts Options) (Output, error) {
	return c.measureWith(units, opts, new(searchMemo))
}

func (c buildCache) measureWith(units []ir.Unit, opts Options, memo *searchMemo) (Output, error) {
	if opts.C2D != C2DOff {
		if !opts.Target.EFM8SB1() || opts.Semihosting != 0 {
			return Output{}, fmt.Errorf("-stdout=c2d requires EFM8SB1 without -semihosting")
		}
		var delay int
		switch opts.C2D {
		case C2DGPIO:
			delay = 96
		case C2DPico:
			delay = 6
		default:
			return Output{}, fmt.Errorf("invalid C2D timing mode")
		}
		runtime, err := opts.runtimeUnit("<c2d>", c2dRuntime, fmt.Sprintf("C2D_DELAY=%d", delay))
		if err != nil {
			return Output{}, err
		}
		units = append(slices.Clip(units), runtime)
	}
	if opts.Semihosting != 0 {
		runtime, err := opts.semihostUnit()
		if err != nil {
			return Output{}, err
		}
		units = append(slices.Clip(units), runtime)
	}
	if opts.Threads != 0 || opts.FastSwitch {
		c.dir = ""
		runtime, err := opts.threadRuntime()
		if err != nil {
			return Output{}, err
		}
		units = append(slices.Clip(units), runtime)
	}
	c.stats = opts.Stats
	memo.stats = opts.Stats
	memo.target = opts.Target
	memo.listing = opts.Listing != nil
	memo.profile = opts.Profile
	for _, u := range units {
		if !utf8.ValidString(u.Name) || !utf8.Valid(u.Source) {
			c.dir = ""
			break
		}
	}
	for _, handler := range opts.Interrupts {
		if !utf8.ValidString(handler) {
			c.dir = ""
		}
	}
	var project, image digest
	if c.dir != "" {
		project, image = c.keys(units, opts)
		var out Output
		// HTML needs the linked template's row IDs and current source files.
		if opts.Listing == nil && c.read(image, &out) && len(out.Image) > 0 {
			return out, nil
		}
	}
	var done func()
	if memo.stats != nil {
		done = memo.stats.parse.measure()
	}
	p, pooled, err := ir.ParseUnitVariants(units, opts.Interrupts, ir.MemoryModel{Skipped: opts.skipped, Threads: opts.Threads, RecursionStack: opts.RecursionStack, FarPointers: opts.Target.FarPointers(), XDATABytes: opts.Target.AllocatableXDATA()})
	if done != nil {
		done()
	}
	if err != nil {
		return Output{}, err
	}
	if pooled == nil {
		return c.measureLinked(units, opts, memo, p, project, image)
	}
	// Each layout owns its table spans, source references and cached image.
	build := func(q *ir.Program, m *searchMemo, tag byte) (Output, error) {
		key := sha256.Sum256(append(image[:], tag))
		return c.measureLinked(units, opts, m, q, project, key)
	}
	listing := opts.Listing
	base, err := build(p, memo, 0)
	if listing != nil {
		opts.Listing = &SourceListing{Sources: listing.Sources}
	}
	other := &searchMemo{stats: memo.stats, target: memo.target, listing: memo.listing, profile: memo.profile}
	opt, fail := build(pooled, other, 1)
	if fail == nil && (err != nil || compareImages(opt, base) < 0) {
		if listing != nil {
			*listing = *opts.Listing
		}
		base, err = opt, nil
	}
	if err == nil && c.dir != "" {
		c.write(image, base)
	}
	return base, err
}

func (c buildCache) measureLinked(units []ir.Unit, opts Options, memo *searchMemo, p *ir.Program, project, image digest) (Output, error) {
	var done func()
	if opts.Semihosting != 0 {
		pruneSemihost(p)
	}
	p.FastSwitch = opts.FastSwitch
	if opts.Threads != 0 && p.TickHandler == "" {
		return Output{}, fmt.Errorf("missing firmware scheduler tick interrupt")
	}
	if len(opts.IRQPriorities) > 0 {
		if p.FirmwareIRQs {
			return Output{}, fmt.Errorf("cannot override firmware interrupt priorities")
		}
		p.IRQPriorities = maps.Clone(opts.IRQPriorities)
	}
	if err := checkPriorities(p, opts.Target); err != nil {
		return Output{}, err
	}
	if opts.Target.Name != "" {
		for v := range p.Interrupts {
			if !opts.Target.SupportsVector(v) {
				return Output{}, fmt.Errorf("interrupt vector %d unavailable on %s", v, opts.Target.Name)
			}
		}
	}
	if opts.SpeedLimit != nil {
		for j := range p.Funcs {
			f := &p.Funcs[j]
			f.HotDisabled = f.Hot != 0 && *opts.SpeedLimit == 0
			f.Hot = min(*opts.SpeedLimit, f.Hot)
			for k, i := range f.Code {
				if i.Region != nil && i.Region.Level > *opts.SpeedLimit {
					r := *i.Region
					r.Level = *opts.SpeedLimit
					f.Code[k].Region = &r
					if r.Level == 0 {
						f.Code[k].Region = nil
					}
				}
			}
		}
	}
	if c.dir == "" && opts.Listing == nil {
		return memo.measureHot(p, opts.Trial)
	}
	if memo.stats != nil {
		done = memo.stats.analysis.measure()
	}
	indexed, lines := sourceRefs(p)
	indexed.Listing = memo.listing
	baseline, evaluated, err := evaluationPair(indexed)
	if done != nil {
		done()
	}
	if err != nil {
		return memo.measureHot(p, opts.Trial)
	}
	// Assembly overflows carry a single source reference. Replay other
	// diagnostics with original lines, including errors from speed variants.
	retry := func(err error) (Output, error) {
		if id, ok := err.(codeOverflow); ok && id > 0 && int(id) < len(lines) {
			return Output{}, codeOverflow(lines[id])
		}
		return memo.measureHot(p, opts.Trial)
	}
	if c.dir == "" {
		out, err := memo.measureEvaluated(baseline, evaluated, opts.Trial)
		var src linkedTemplate
		if err != nil || !src.resolve(&out, lines) {
			return retry(err)
		}
		opts.Listing.record(p, &src, units)
		out.finishDiagnostics(p)
		return out, nil
	}
	// A profile is tied to every byte of the baseline image, including
	// CODE tables. Do not patch new table bytes past the identity check.
	var template digest
	if opts.Profile == nil {
		template = linkedKey(project, indexed)
		if baseline != indexed {
			template = linkedKey(template, baseline)
		}
		// A lookup folded into an immediate depends on the table payload.
		if evaluated != indexed {
			template = linkedKey(template, evaluated)
		}
		for _, specialized := range memo.tableVariants(evaluated, opts.Trial) {
			template = linkedKey(template, specialized)
		}
	}
	var src linkedTemplate
	if out, ok := c.reuseLinked(template, p.Tables, lines, &src); ok && (!memo.listing || out.Conventions != nil) {
		opts.Listing.record(p, &src, units)
		out.Map.Metadata = evaluated.Metadata
		out.finishDiagnostics(p)
		c.write(image, out)
		src.Image, src.Tables = image, p.Tables
		c.write(template, src)
		c.trim()
		return out, nil
	}
	var saved savedSearch
	memo.previous = make(map[digest][]byte)
	memo.seeds = make(map[digest]savedLayout)
	memo.scores.previous = make(map[digest]int)
	if c.read(project, &saved) {
		for _, v := range saved.Paths {
			var paths pressurePaths
			if len(v.Data) <= 65536 && json.Unmarshal(v.Data, &paths) == nil && memo.pressureBudget.admit(&memo.pressure, int64(len(v.Data)*4+512), 2<<20) {
				memo.pressure.Store(v.Key, paths)
			}
		}
		for _, v := range saved.Scores {
			memo.scores.previous[v.Key] = v.Value
		}
		memo.facts.previous = make(map[digest][]byte, len(saved.Facts))
		for _, f := range saved.Facts {
			memo.facts.previous[f.Key] = f.Data
		}
		for _, l := range saved.Layouts {
			memo.seeds[l.Key] = l
		}
		for _, r := range saved.Orders {
			memo.previous[r.Key] = r.Perm
		}
	}
	out, err := memo.measureEvaluated(baseline, evaluated, opts.Trial)
	src = linkedTemplate{Image: image, Tables: p.Tables}
	if err != nil || !src.resolve(&out, lines) {
		return retry(err)
	}
	opts.Listing.record(p, &src, units)
	scores := memo.scores.save()
	// Preserve recent decisions across intervening edits. Only a matching
	// key can reuse a score. New records come first in the entry budget.
	for _, old := range saved.Scores {
		if len(scores) >= 1<<17 {
			break
		}
		if _, replaced := memo.scores.current.Load(old.Key); !replaced {
			scores = append(scores, old)
		}
	}
	saved = savedSearch{Facts: memo.facts.save(), Scores: scores}
	memo.pressure.Range(func(k, v any) bool {
		data, _ := json.Marshal(v)
		saved.Paths = append(saved.Paths, savedFact{k.(digest), data})
		return true
	})
	memo.orders.Range(func(k, v any) bool {
		saved.Orders = append(saved.Orders, savedOrder{k.(digest), v.([]byte)})
		return true
	})
	memo.layouts.Range(func(_, v any) bool { saved.Layouts = append(saved.Layouts, v.(savedLayout)); return true })
	if len(saved.Paths)+len(saved.Orders)+len(saved.Layouts)+len(saved.Facts)+len(saved.Scores) > 0 {
		c.write(project, saved)
	}
	out.finishDiagnostics(p)
	c.write(image, out)
	if template != (digest{}) {
		c.write(template, src)
	}
	c.trim()
	return out, nil
}

const maxEntry = 128 << 20
const maxCache = 1 << 30

func (c buildCache) path(k digest) string {
	return filepath.Join(c.dir, hex.EncodeToString(k[:])+".cache")
}

func (c buildCache) read(k digest, dst any) bool {
	if c.stats != nil {
		defer c.stats.cacheRead.measure()()
	}
	f, err := os.Open(c.path(k))
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxEntry || info.Size() <= sha256.Size {
		return false
	}
	b := make([]byte, int(info.Size()))
	if _, err = io.ReadFull(f, b); err != nil {
		return false
	}
	if c.stats != nil {
		c.stats.readBytes.Add(info.Size())
	}
	payload := b[sha256.Size:]
	h := sha256.New()
	h.Write(k[:])
	h.Write(payload)
	if !bytes.Equal(h.Sum(nil), b[:sha256.Size]) {
		return false
	}
	if s, ok := dst.(*savedSearch); ok {
		return s.decode(payload)
	}
	return json.Unmarshal(payload, dst) == nil
}

func (c buildCache) write(k digest, value any) {
	if c.stats != nil {
		defer c.stats.cacheWrite.measure()()
	}
	var payload []byte
	if s, ok := value.(savedSearch); ok {
		payload = s.encode(maxEntry - sha256.Size)
	} else {
		var err error
		payload, err = json.Marshal(value)
		if err != nil {
			return
		}
	}
	if len(payload)+sha256.Size > maxEntry || os.MkdirAll(c.dir, 0700) != nil {
		return
	}
	f, err := os.CreateTemp(c.dir, ".pending-")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	h.Write(k[:])
	h.Write(payload)
	_, err = f.Write(h.Sum(nil))
	if err == nil {
		_, err = f.Write(payload)
	}
	if closeErr := f.Close(); err == nil && closeErr == nil {
		if os.Rename(f.Name(), c.path(k)) == nil && c.stats != nil {
			c.stats.writtenBytes.Add(int64(len(payload) + sha256.Size))
		}
	}
}

// Evict oldest publications first. Concurrent readers retain open files.
func (c buildCache) trim() {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	var files []os.FileInfo
	var size int64
	for _, e := range entries {
		stem, ok := strings.CutSuffix(e.Name(), ".cache")
		if !ok || len(stem) != sha256.Size*2 {
			continue
		}
		if _, err := hex.DecodeString(stem); err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		size += info.Size()
		files = append(files, info)
	}
	if size <= maxCache && len(files) <= 256 {
		return
	}
	slices.SortFunc(files, func(a, b os.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for i, f := range files {
		if size <= maxCache && len(files)-i <= 256 {
			break
		}
		if os.Remove(filepath.Join(c.dir, f.Name())) == nil {
			size -= f.Size()
		}
	}
}
