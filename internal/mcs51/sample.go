package mcs51

import (
	"math/rand/v2"

	"github.com/addrummond/djnz51/internal/ir"
)

const DefaultInlineSeed uint64 = 1

// Placement and scheduling retries share the enclosing build's seed.
func (m *searchMemo) seed() uint64 {
	for ; m != nil; m = m.parent {
		if m.inlineSeed != nil {
			return *m.inlineSeed
		}
	}
	return DefaultInlineSeed
}

type inlineSurvey struct {
	second           int
	shortlist        []int
	sample, deferred []int
}

// A staged first round also tracks a close runner-up. Other rounds
// need the survey only when a family is large enough to sample.
func (m *searchMemo) sampleRound(p *ir.Program, names []string, hot hotSet, runner bool) *inlineSurvey {
	var s inlineSurvey
	helpers := len(names)
	if helpers > 0 && names[0] == "" {
		helpers--
	}
	if helpers >= 64 && m != nil && m.profile == nil && len(hot) == 0 {
		s.groupHelpers(p, names, m.seed())
	}
	if runner || len(s.deferred) > 0 {
		return &s
	}
	return nil
}

// Group single-use leaves by caller and typed instruction sequence.
// Constants, names and call sites can change linked cost, so this is a
// sampling heuristic only. Keep unusual bodies and both ends of each group.
func (s *inlineSurvey) groupHelpers(p *ir.Program, names []string, seed uint64) {
	type shape struct {
		caller     int
		ops, temps string
	}
	callers := make(map[string]int)
	for id, f := range p.Funcs {
		for _, i := range f.Code {
			if i.Op == ir.OpCall {
				callers[i.Name] = id
			}
		}
	}
	groups := make(map[shape][]int)
	start := 0
	if names[0] == "" {
		start = 1
	}
	j := start
next:
	for _, f := range p.Funcs {
		if j == len(names) {
			break
		}
		if f.Name != names[j] {
			continue
		}
		idx := j
		j++
		ops := make([]byte, len(f.Code))
		for pc, i := range f.Code {
			if i.Op == ir.OpCall || i.Op == ir.OpAsm || i.Region != nil || i.Atomic != nil {
				continue next
			}
			ops[pc] = byte(i.Op)
		}
		key := shape{callers[f.Name], string(ops), string(f.Temps)}
		groups[key] = append(groups[key], idx)
	}
	var skip []bool
	const probes = 12
	for _, group := range groups {
		if len(group) < 2*probes {
			continue
		}
		if skip == nil {
			skip = make([]bool, len(names))
		}
		for _, idx := range group {
			skip[idx] = true
		}
		// A constant stride can land on the same part of every repeated
		// pattern. Restart the generator for each group so map order and
		// edits to other groups cannot move its probes.
		rng := rand.New(rand.NewPCG(seed, 2))
		skip[group[0]], skip[group[len(group)-1]] = false, false
		const bins = probes - 2
		for i := range bins {
			lo := 1 + i*(len(group)-2)/bins
			hi := 1 + (i+1)*(len(group)-2)/bins
			skip[group[lo+rng.IntN(hi-lo)]] = false
		}
	}
	if skip != nil {
		for i := start; i < len(names); i++ {
			if skip[i] {
				s.deferred = append(s.deferred, i)
			} else {
				s.sample = append(s.sample, i)
			}
		}
	}
}

// A zero size means the link was cut off beyond the runner-up window
// or the helper was deferred. A negative size needs a full search.
func clearInlineWin(sizes []int, out Output) bool {
	// A few bytes can affect deployment close to the flash boundary.
	if out.Image == nil || !fitsFlash(out) {
		return false
	}
	for addr := range out.Image {
		if int(addr)+surveyWindow >= out.Map.Device().FlashBytes {
			return false
		}
	}
	best := out.size()
	for _, size := range sizes {
		if size != 0 && size <= best+inlineSlack {
			return false
		}
	}
	return true
}

// A short single-use body generally costs a call and return when kept
// separate. Early exits can replace jumps, and a trailing call can
// become a tail jump. Keep these opportunities and larger bodies where
// changes in frame sharing and register pressure are harder to predict.
func cheapInline(f ir.Func) bool {
	if len(f.Code) == 0 || len(f.Code) >= 32 || f.Code[len(f.Code)-1].Op != ir.OpRet {
		return false
	}
	for i, op := range f.Code {
		if op.Region != nil || op.Atomic != nil || op.Op == ir.OpAsm {
			return false
		}
		if op.Op == ir.OpRet && i < len(f.Code)-1 || op.Op == ir.OpCall && i == len(f.Code)-2 {
			return false
		}
	}
	return true
}

// Page boundaries and outlining can still make a small helper worth
// keeping. Sample one per group in source order and price the selected
// exclusions with the ordinary linker. Include the fully inlined image.
func (m *searchMemo) screenInline(p *ir.Program, names []string, best Output, s *inlineSurvey) *inlineSurvey {
	if len(names) < 24 || m == nil || m.profile != nil || s != nil && len(s.deferred) > 0 {
		return s
	}
	if len(best.Map.FixedCode) > 0 || !clearInlineWin(nil, best) {
		return s
	}
	small := make(map[string]bool)
	for _, f := range p.Funcs {
		if cheapInline(f) {
			small[f.Name] = true
		}
	}
	var group, probes []int
	rng := rand.New(rand.NewPCG(m.seed(), 3))
	for i, name := range names {
		if !small[name] {
			probes = append(probes, i)
			continue
		}
		group = append(group, i)
		if len(group) == 4 {
			probes = append(probes, group[rng.IntN(len(group))])
			group = group[:0]
		}
	}
	if len(group) > 0 {
		probes = append(probes, group[rng.IntN(len(group))])
	}
	if len(probes) == len(names) {
		return s
	}
	if s == nil {
		s = &inlineSurvey{}
	}
	s.shortlist = probes
	return s
}
