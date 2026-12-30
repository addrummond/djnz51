package mcs51

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// A spill moves locals to globals. Use their count only to find a likely
// bottleneck at the same stage of a different candidate's spill search.
// A hit is a suggestion of where to look, never a cached verdict.
type pressurePaths [][]string

func pressureKey(p *ir.Program) digest {
	return sha256.Sum256(fmt.Appendf(nil, "pressure %d", len(p.Globals)))
}

// Under pressure callers retain only the prefix ending at CallFloor.
// The high water mark of a subtree is the larger of the caller's own
// frame and that prefix plus the largest child. Keep one path attaining
// this maximum per root. Packing from the top preserves prefix lengths.
func (memo *searchMemo) rememberPressure(p *ir.Program, facts []*functionFacts, m Map) {
	if memo == nil || m.CallFloor == nil {
		return
	}
	calls := make(map[string][]string, len(facts))
	for _, x := range facts {
		calls[x.fn.Name] = x.calls
	}
	peak := map[string]int{}
	next := map[string]string{}
	var visit func(string) int
	visit = func(name string) int {
		if n, ok := peak[name]; ok {
			return n
		}
		n := m.Frames[name]
		keep := m.CallFloor[name] - m.FrameBase[name]
		for _, child := range calls[name] {
			if high := keep + visit(child); high > n {
				n, next[name] = high, child
			}
		}
		peak[name] = n
		return n
	}
	var paths pressurePaths
	add := func(root string) {
		if visit(root) == 0 {
			return
		}
		var path []string
		for v := root; v != ""; v = next[v] {
			path = append(path, v)
		}
		paths = append(paths, path)
	}
	add("main")
	for _, irq := range m.Interrupts {
		add(irq.Handler)
	}
	if len(paths) > 0 {
		data, _ := json.Marshal(paths)
		if memo.pressureBudget.admit(&memo.pressure, int64(len(data)*4+512), 2<<20) {
			memo.pressure.Store(pressureKey(p), paths)
		}
	}
}

// Prove that even the most aggressive caller overlap won't fit. Recheck
// each edge and use current selection, leaf status and imported bounds.
// An edit elsewhere can invalidate a frame through its named operands.
// Equal-priority handlers share storage, so count only the largest path.
func (memo *searchMemo) exceedsDirect(p *ir.Program, facts []*functionFacts, direct map[string]place.Location, volatile map[string]bool, bounds map[string]bound, required int) bool {
	if memo == nil {
		return false
	}
	v, ok := memo.pressure.Load(pressureKey(p))
	if !ok {
		return false
	}
	byName := make(map[string]*functionFacts, len(facts))
	for _, x := range facts {
		byName[x.fn.Name] = x
	}
	levels := map[int]int{}
	main := 0
	for _, path := range v.(pressurePaths) {
		if len(path) == 0 || len(path) > len(facts) {
			continue
		}
		high := 0
		for i, name := range path {
			x := byName[name]
			if x == nil || i+1 < len(path) && !slices.Contains(x.calls, path[i+1]) {
				break
			}
			pl := memo.selectFacts(x, direct, volatile)
			pl.bounds = bounds
			fr, size := layoutFrame(x.fn, pl, 8, len(x.calls) == 0)
			if i+1 < len(path) {
				high += fr.keep - 8
				continue
			}
			high += size
			if path[0] == "main" {
				main = max(main, high)
				break
			}
			for vector, handler := range p.Interrupts {
				if handler == path[0] {
					level := p.IRQPriorities[vector]
					levels[level] = max(levels[level], high)
					break
				}
			}
		}
	}
	for _, n := range levels {
		main += n
	}
	return required+main > 120
}
