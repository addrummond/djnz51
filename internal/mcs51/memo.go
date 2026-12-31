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
	reverseSlots              bool // Isolated differential candidates only.
	skipPeephole, skipOutline bool // Differential probes only.
	stats                     *BuildStats
	deferWordArithmetic       bool // Price word arithmetic separately on the winning graph.
	upperFirst                atomic.Bool
	regions                   *regionSurvey
	survey                    bool // Compare probes before optimizing the winning program.
	slots                     chan struct{}
	exactRAM                  bool // Only set for the placement failure retry.
	target                    target.Profile
	profile                   *SpeedProfile
	listing                   bool
	layouts                   sync.Map // digest to savedLayout
	seeds                     map[digest]savedLayout
	orders                    sync.Map // digest to delta-encoded permutation
	previous                  map[digest][]byte

	orderBudget, layoutBudget, planBudget memoBudget
	incomplete                            atomic.Bool

	summaries      sync.Map // First instruction to immutable function summary.
	summaryBudget  memoBudget
	roots          map[string]*functionFacts
	facts          boundCache
	scores         scoreBook
	pressure       sync.Map // spill stage to pressurePaths
	pressureBudget memoBudget
	plans          sync.Map
	outlines       chan *outlineScratch

	collectBanks      *bankOptions
	bankUse           *bankOptions
	parent            *searchMemo // Project cache for isolated final placement searches.
	schedule          bool
	rankRegisters     bool
	repriceArithmetic bool // A different arithmetic form can win even if scheduling moves nothing.
	refineSize        int  // Nonzero only for the final page search on a winning image.
}

type digest [sha256.Size]byte

// The ordering heuristic only observes the initial addresses, routine
// lengths and call endpoints. Number routines in input order, including
// pinned main so that edges into and out of it keep their exact offsets.
func orderKey(all []*routine, pinned int) digest {
	buf, _ := layoutBuffers.Get().([]byte)
	buf = buf[:0]
	defer func() {
		if cap(buf) <= 4<<20 {
			layoutBuffers.Put(buf[:0])
		}
	}()
	put := func(n int) { buf = binary.AppendVarint(buf, int64(n)) }
	put(-1) // Symmetric endpoint encoding.
	put(pinned)
	put(len(all))
	for i, r := range all {
		r.index = i
	}
	for _, r := range all {
		put(r.addr)
		put(r.size)
		put(len(r.calls))
		for _, edge := range r.calls {
			put(edge.other.index)
			put(edge.local)
			put(edge.remote)
		}
	}
	return sha256.Sum256(buf)
}

func (m *searchMemo) order(all []*routine, pinned int) bool {
	order := all[pinned:]
	if m == nil || m.previous == nil {
		return orderRoutines(order)
	}
	var done func()
	if m.stats != nil {
		done = m.stats.orderKeys.measure()
	}
	key := orderKey(all, pinned)
	if done != nil {
		done()
	}
	packed, ok := m.previous[key]
	current, local := m.orders.Load(key)
	if local {
		packed, ok = current.([]byte), true
	}
	if ok {
		if perm, valid := unpackOrder(packed, len(all), pinned); valid {
			if m.stats != nil {
				m.stats.orderHits.Add(1)
				m.stats.orderReuse.hit(local)
			}
			if !local {
				m.saveOrder(key, packed)
			}
			if len(perm) == 0 {
				return false
			}
			src := slices.Clone(all)
			for i, j := range perm {
				order[i] = src[j]
			}
			return true
		}
	}
	changed := orderRoutines(order)
	var data []byte
	if changed {
		data = make([]byte, 0, len(order))
		prev := 0
		for _, r := range order {
			data = binary.AppendVarint(data, int64(r.index-prev))
			prev = r.index
		}
	}
	m.saveOrder(key, data)
	return changed
}

func (m *searchMemo) saveOrder(key digest, data []byte) {
	if m.orderBudget.admit(&m.orders, int64(160+len(data)), 48<<20) {
		m.orders.Store(key, data)
	}
}

func unpackOrder(data []byte, n, pinned int) ([]int, bool) {
	if len(data) == 0 {
		return nil, true
	}
	if len(data) < n-pinned {
		return nil, false
	}
	perm := make([]int, n-pinned)
	prev := 0
	for i := range perm {
		delta, used := binary.Varint(data)
		if used <= 0 || delta > int64(n) || delta < -int64(n) {
			return nil, false
		}
		prev += int(delta)
		perm[i] = prev
		data = data[used:]
	}
	return perm, len(data) == 0 && validOrder(perm, n, pinned)
}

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
			m.stats.selectionHits.Add(1)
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
			m.stats.matchHits.Add(1)
		}
		pl := selectWindows(f, loc, vol, starts)
		pl.deferWordArithmetic = m.deferWordArithmetic
		pl.frames = &frameCache{owner: owner, inputs: x.inputs, labels: funcLabels(f)}
		return pl
	})
	if !owner.planBudget.admit(&owner.plans, int64(len(f.Code)+1)*512, 192<<20) {
		return pending()
	}
	build, _ := owner.plans.LoadOrStore(key, pending)
	return build.(func() plan)()
}
func boolValue(v bool) byte {
	if v {
		return 1
	}
	return 0
}

// An empty permutation records that no reordering improved the score.
func validOrder(perm []int, n, pinned int) bool {
	if len(perm) == 0 {
		return true
	}
	if len(perm) != n-pinned {
		return false
	}
	seen := make([]bool, n)
	for _, j := range perm {
		if j < pinned || j >= n || seen[j] {
			return false
		}
		seen[j] = true
	}
	return true
}

// All candidates sharing a selection use the same names for its IR
// positions, even when their byte addresses and register assignments differ.
func funcLabels(f ir.Func) []string {
	labels := make([]string, len(f.Code))
	for i := range labels {
		labels[i] = f.Name + "." + strconv.Itoa(i)
	}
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
	owner     *searchMemo
}

type frameKey struct {
	base   int
	leaf   bool
	bounds string
}

func layoutFrame(f ir.Func, p plan, base int, leaf bool) (frame, int) {
	if p.frames == nil {
		return computeFrame(f, p, base, leaf)
	}
	var scratch [128]byte
	buf := appendBounds(scratch[:0], p.frames.inputs, p.bounds)
	key := frameKey{base, leaf, string(buf)}
	type result struct {
		fr     frame
		size   int
		origin int
	}
	if cached, ok := p.frames.entries.Load(key); ok {
		r := cached.(result)
		return r.fr, r.size
	}
	var fr frame
	var size int
	template := frameKey{leaf: leaf, bounds: key.bounds}
	if cached, ok := p.frames.templates.Load(template); ok && base >= 8 {
		r := cached.(result)
		fr, size = r.fr.rebase(base-r.origin), r.size
	} else {
		fr, size = computeFrame(f, p, base, leaf)
	}
	if p.frames.owner == nil || p.frames.owner.planBudget.admit(&p.frames.owner.plans, int64(len(f.Code)+1)*96, 192<<20) {
		r := result{fr, size, base}
		if base >= 8 && base+size <= literalBase {
			p.frames.templates.LoadOrStore(template, r)
		}
		p.frames.entries.Store(key, r)
	}
	return fr, size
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
