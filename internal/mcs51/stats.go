package mcs51

import (
	"encoding/json"
	"io"
	"runtime"
	"sync/atomic"
	"time"
)

// BuildStats is optional. Worker durations include nested stages and overlap
// across parallel candidates. Wall time and allocations cover the whole build.
type BuildStats struct {
	cleanupHits, cleanupChecks                               atomic.Int64
	loweringHits                                             atomic.Int64
	layoutKeys, orderSearch, scoreKeys, registerKeys         stage
	layoutReuse, scoreReuse, registerReuse                   cacheReuse
	pressureSkips, roundSkips                                atomic.Int64
	probes                                                   atomic.Int64
	selectionReuse, boundReuse                               cacheReuse
	boundMisses                                              atomic.Int64
	rejected                                                 atomic.Int64
	readBytes, writtenBytes, placed, emitted, failed, pruned atomic.Int64

	cacheRead, cacheWrite, analysis, selection stage
	lowering, registers, scheduling, linking   stage

	start  time.Time
	before runtime.MemStats

	preprocess, parse, search, placement, outline, pages stage

	candidates, layoutHits, skipped, selections atomic.Int64
}

// Count the source actually used. Once promoted into the current memo,
// a repeated lookup of a previous result is a local hit.
type cacheReuse struct{ local, previous atomic.Int64 }

func (r *cacheReuse) hit(local bool) {
	if local {
		r.local.Add(1)
	} else {
		r.previous.Add(1)
	}
}

func (r *cacheReuse) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]int64{"local": r.local.Load(), "previous": r.previous.Load()})
}

type stage struct{ calls, ns atomic.Int64 }

func (s *stage) measure() func() {
	start := time.Now()
	return func() {
		s.calls.Add(1)
		s.ns.Add(time.Since(start).Nanoseconds())
	}
}

func (s *stage) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{"calls": s.calls.Load(),
		"ms": float64(s.ns.Load()) / 1e6})
}

func NewBuildStats() *BuildStats {
	s := &BuildStats{}
	runtime.ReadMemStats(&s.before)
	s.start = time.Now()
	return s
}

func (s *BuildStats) Write(w io.Writer) error {
	elapsed := time.Since(s.start)
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return json.NewEncoder(w).Encode(map[string]any{
		"cleanup_reuse":      map[string]int64{"stable_nodes": s.cleanupHits.Load(), "eligible_nodes": s.cleanupChecks.Load()},
		"lowering_hits":      s.loweringHits.Load(),
		"layout_keys":        &s.layoutKeys,
		"order_search":       &s.orderSearch,
		"register_keys":      &s.registerKeys,
		"register_reuse":     &s.registerReuse,
		"score_keys":         &s.scoreKeys,
		"selection_reuse":    &s.selectionReuse,
		"bound_reuse":        &s.boundReuse,
		"layout_reuse":       &s.layoutReuse,
		"score_reuse":        &s.scoreReuse,
		"wall_ms":            float64(elapsed) / 1e6,
		"alloc_objects":      m.Mallocs - s.before.Mallocs,
		"alloc_bytes":        m.TotalAlloc - s.before.TotalAlloc,
		"gc_cycles":          m.NumGC - s.before.NumGC,
		"pause_ms":           float64(m.PauseTotalNs-s.before.PauseTotalNs) / 1e6,
		"bound_reused":       s.boundReuse.previous.Load(),
		"bound_computed":     s.boundMisses.Load(),
		"rejected_by_score":  s.rejected.Load(),
		"probe_hits":         s.probes.Load(),
		"rejected_by_path":   s.pressureSkips.Load(),
		"skipped_candidates": s.roundSkips.Load(),
		"candidates":         s.candidates.Load(),
		"layout_hits":        s.layoutHits.Load(),
		"skipped_layouts":    s.skipped.Load(),
		"selection_replays":  s.selectionReuse.previous.Load(),
		"selection_hits":     s.selectionReuse.local.Load(),
		"selections":         s.selections.Load(),
		"preprocess":         &s.preprocess,
		"cache_read":         &s.cacheRead,
		"cache_write":        &s.cacheWrite,
		"read_bytes":         s.readBytes.Load(),
		"written_bytes":      s.writtenBytes.Load(),
		"analysis":           &s.analysis,
		"selection":          &s.selection,
		"lowering":           &s.lowering,
		"registers":          &s.registers,
		"scheduling":         &s.scheduling,
		"linking":            &s.linking,
		"placed":             s.placed.Load(),
		"emitted":            s.emitted.Load(),
		"failed":             s.failed.Load(),
		"pruned":             s.pruned.Load(),
		"parse":              &s.parse,
		"search":             &s.search,
		"placement":          &s.placement,
		"outline":            &s.outline,
		"pages":              &s.pages,
	})
}
