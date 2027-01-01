package mcs51

import (
	"crypto/sha256"
	"encoding/binary"
	"maps"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
	"github.com/addrummond/djnz51/internal/target"
)

// Each build owns its memo. Workers share read-only selection plans and
// permutations. A nil receiver bypasses both caches for differential tests.
type searchMemo struct {
	buffers                   *assemblyBuffers
	reverseSlots              bool // Isolated differential candidates only.
	skipPeephole, skipOutline bool // Differential probes only.
	stats                     *BuildStats
	inlineSeed                *uint64
	deferWordArithmetic       bool // Price word arithmetic separately on the winning graph.
	upperFirst                atomic.Bool
	regions                   *regionSurvey
	sampleFallback            bool // Keep helper sampling when the preliminary link fails.
	survey                    bool // Compare probes before optimizing the winning program.
	slots                     chan struct{}
	exactRAM                  bool // Only set for the placement failure retry.
	target                    target.Profile
	profile                   *SpeedProfile
	listing                   bool
	layouts                   sync.Map // digest to savedLayout
	seeds                     map[digest]savedLayout

	layoutBudget, planBudget memoBudget
	incomplete               atomic.Bool

	cleanup        sync.Map // Stable register and peephole regions.
	cleanupBudget  memoBudget
	summaries      sync.Map // First instruction to immutable function summary.
	summaryBudget  memoBudget
	roots          map[*ir.Inst]*functionFacts
	facts          boundCache
	scores         scoreBook
	pressure       sync.Map // spill stage to pressurePaths
	pressureBudget memoBudget
	labels         sync.Map // Function name to immutable instruction labels.
	plans          sync.Map
	outlines       chan *outlineScratch

	windowLink        *windowTrial
	collectBanks      *bankOptions
	bankUse           *bankOptions
	parent            *searchMemo // Project cache for isolated final placement searches.
	schedule          bool
	rankRegisters     bool
	repriceArithmetic bool // A different arithmetic form can win even if scheduling moves nothing.
	refineScheduled   bool
	refineSize        int // Nonzero only for the final page search on a winning image.
}

type digest [sha256.Size]byte

// Selection reads storage and volatility only for named operands in the
// function. Frame addresses and global bounds are supplied after selection.
func (m *searchMemo) selection(f ir.Func, loc map[string]place.Location, vol map[string]bool) plan {
	if m == nil {
		return selectCode(f, loc, vol)
	}
	return m.selectFacts(m.factsFor(f), loc, vol)
}

type planKey struct {
	windows, sources digest
}

func (m *searchMemo) selectFacts(x *functionFacts, loc map[string]place.Location, vol map[string]bool) plan {
	f := x.fn
	if m.stats != nil {
		m.stats.selections.Add(1)
	}
	// Scheduling changes code order after selection. Share immutable plans
	// across trials, keeping the arithmetic mode in the key.
	owner := m
	if m.parent != nil && m.schedule && m.parent.reverseSlots == m.reverseSlots {
		owner = m.parent
	}
	var scratch [256]byte
	buf := append(scratch[:0], "selection"...)
	buf = append(buf, x.key[:]...)
	buf = append(buf, boolValue(m.deferWordArithmetic))
	for _, name := range x.names {
		l := loc[name]
		buf = append(buf, byte(l.Space))
		// DATA operands are bound by name during emission. Bit and
		// peripheral selections can capture their physical addresses.
		if l.Space != place.DATA {
			buf = binary.AppendVarint(buf, int64(l.Address))
		}
		buf = append(buf, boolValue(vol[name]))
	}
	key := planKey{sha256.Sum256(buf), x.sources}
	if cached, ok := owner.plans.Load(key); ok {
		if m.stats != nil {
			m.stats.selectionReuse.local.Add(1)
		}
		return cached.(func() plan)()
	}
	// Publish the pending selection before running the matchers. Several
	// parallel inlining trials can reach the same function together.
	pending := sync.OnceValue(func() plan {
		starts := owner.facts.previous[key.windows]
		if len(starts) != (len(f.Code)+7)/8 {
			starts = nil
		}
		if starts != nil && m.stats != nil {
			m.stats.selectionReuse.previous.Add(1)
		}
		pl := selectWindows(f, loc, vol, starts)
		pl.deferWordArithmetic = m.deferWordArithmetic
		pl.frames = &frameCache{owner: owner, inputs: x.inputs, labels: owner.funcLabels(f)}
		return pl
	})
	if !owner.planBudget.admit(&owner.plans, int64(len(f.Code)+1)*512, 192<<20) {
		return pending()
	}
	build, loaded := owner.plans.LoadOrStore(key, pending)
	if loaded && m.stats != nil {
		m.stats.selectionReuse.local.Add(1)
	}
	return build.(func() plan)()
}
func boolValue(v bool) byte {
	if v {
		return 1
	}
	return 0
}

// All candidates sharing a selection use the same names for its IR
// positions, even when their byte addresses and register assignments differ.
func (m *searchMemo) funcLabels(f ir.Func) []string {
	if cached, ok := m.labels.Load(f.Name); ok {
		if labels := cached.([]string); len(labels) >= len(f.Code) {
			return labels[:len(f.Code)]
		}
	}
	labels := make([]string, len(f.Code))
	for i := range labels {
		labels[i] = f.Name + "." + strconv.Itoa(i)
	}
	m.labels.Store(f.Name, labels)
	return labels
}

// A selection plan identifies immutable function IR and code selection.
// Relative layout depends on leaf status and imported bounds. The
// absolute layout also includes the candidate’s frame base. Frame slots and literals stay read-only. Promotion installs its
// incoming-register map on the candidate's own copy of the frame.
type frameCache struct {
	labels    []string
	inputs    []string
	entries   sync.Map
	templates sync.Map
	demands   sync.Map
	lowered   sync.Map // First frame slot to immutable lowered body.
	owner     *searchMemo
}

type frameKey struct {
	base   int
	leaf   bool
	bounds string
}

type frameLayout struct {
	fr           frame
	size, origin int
}

func layoutFrame(f ir.Func, p plan, base int, leaf bool) (frame, int) {
	r := frameAt(f, p, base, leaf)
	return r.fr, r.size
}

func frameAt(f ir.Func, p plan, base int, leaf bool) *frameLayout {
	if p.frames == nil {
		fr, size := computeFrame(f, p, base, leaf)
		return &frameLayout{fr, size, base}
	}
	var scratch [128]byte
	buf := appendBounds(scratch[:0], p.frames.inputs, p.bounds)
	key := frameKey{base, leaf, string(buf)}
	if cached, ok := p.frames.entries.Load(key); ok {
		return cached.(*frameLayout)
	}
	var fr frame
	var size int
	template := frameKey{leaf: leaf, bounds: key.bounds}
	if cached, ok := p.frames.templates.Load(template); ok && base >= 8 {
		r := cached.(*frameLayout)
		fr, size = r.fr.rebase(base-r.origin), r.size
	} else {
		fr, size = computeFrame(f, p, base, leaf)
	}
	r := &frameLayout{fr, size, base}
	if p.frames.owner == nil || p.frames.owner.planBudget.admit(&p.frames.owner.plans, int64(len(f.Code)+1)*96, 192<<20) {
		if base >= 8 && base+size <= literalBase {
			p.frames.templates.LoadOrStore(template, r)
		}
		p.frames.entries.Store(key, r)
	}
	return r
}

// Only physical frame locations move. Register numbers and literal pool
// indices remain stable. The template must fit below literalBase.
func (fr frame) rebase(delta int) frame {
	fr.keep += delta
	fr.scratch += delta
	fr.locals = maps.Clone(fr.locals)
	for k := range fr.locals {
		fr.locals[k] += delta
	}
	relocate := func(slots []int) []int {
		out := slices.Clone(slots)
		for i, x := range out {
			if x >= 8 && x < literalBase {
				out[i] += delta
			}
		}
		return out
	}
	fr.params = relocate(fr.params)
	fr.slots = relocate(fr.slots)
	return fr
}
