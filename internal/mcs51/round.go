package mcs51

import (
	"crypto/sha256"
	"encoding/json"
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
)

// A round compares exclusions against the same incumbent. Its occupied
// size and flash fit determine the comparison. A sampled round also
// checks whether its highest address allows early termination.
// Hash the program *after* folding and specialization, before inlining.
// Numbering changes in other variants must not invalidate this search.
func (m *searchMemo) roundProgram(p *ir.Program, trial, upper bool, hot hotSet) digest {
	if m == nil || m.scores.previous == nil || len(hot) != 0 || m.profile != nil {
		return digest{}
	}
	q := *p
	q.Contributors = nil
	q.MainMapping = nil
	q.Funcs = slices.Clone(p.Funcs)
	for i, f := range q.Funcs {
		code := slices.Clone(f.Code)
		for j := range code {
			code[j].Line = 0
			// Inline assembly is opaque to outlining, tail folding and
			// placement. Keep its clobbers, constraints, scratch space,
			// relocations and widths. Only the emitted bytes may change.
			if a := code[j].Assembly(); a != nil && code[j].Atomic == nil {
				block := *a
				block.Rows = slices.Clone(a.Rows)
				for k, row := range block.Rows {
					block.Rows[k].Bytes = make([]byte, len(row.Bytes))
				}
				code[j].InstExtra = &ir.InstExtra{Block: &block}
			}
		}
		q.Funcs[i].Code = code
	}
	h := sha256.New()
	h.Write([]byte("exclusion program"))
	// The surrounding project namespace also binds the compiler and options.
	if json.NewEncoder(h).Encode([]any{q, p.DirectLimit, m.target, trial, upper, m.listing, m.exactRAM, m.deferWordArithmetic}) != nil {
		return digest{}
	}
	return digest(h.Sum(nil))
}

func (m *searchMemo) searchRound(program digest, keep hotSet, names []string, variant func(string) (*ir.Program, []int), best Output, trial, upper bool, hot hotSet, first int, runner *inlineSurvey) (Output, int) {
	if program == (digest{}) || len(names) > 65535 {
		return m.inlineRound(names, variant, best, trial, upper, hot, first, runner)
	}
	// A sampled follow-up can skip exclusions only with enough flash
	// above the incumbent. Equal byte counts can leave different holes.
	sampled := runner != nil && len(runner.deferred) > 0
	headroom := sampled && names[0] != "" && clearInlineWin(nil, best)
	// The same incumbent size can qualify for different exclusions.
	var shortlist []int
	if runner != nil {
		shortlist = runner.shortlist
	}
	data, _ := json.Marshal([]any{shortlist, program, keep, names, best.Image != nil, best.size(), fitsFlash(best), sampled, headroom})
	key := sha256.Sum256(data)
	// A partial cache may contain only one of the two decisions.
	trackSecond := runner != nil && names[0] == ""
	var secondKey digest
	if trackSecond {
		secondKey = sha256.Sum256(append(data, "runner"...))
		saved := m.scores.previous[secondKey]
		if saved >= 1 && saved <= len(names) {
			runner.second = saved - 1
		} else {
			runner.second = -1
		}
	}
	// 1 denotes a round where even the best exclusion lost. Otherwise
	// rebuild the winning candidate and its ordinary-stack retry so the
	// current invocation supplies every source location and emitted byte.
	if saved := m.scores.previous[key]; saved >= 1 && saved <= len(names)+1 && (!trackSecond || runner.second >= 0) {
		winner := saved - 2
		out := best
		if winner >= 0 {
			var picked int
			out, picked = m.inlineRound(names[winner:winner+1], variant, best, trial, upper, hot, 0, nil)
			if picked < 0 {
				return m.inlineRound(names, variant, best, trial, upper, hot, first, runner)
			}
		}
		m.scores.record(key, saved)
		if trackSecond {
			m.scores.record(secondKey, runner.second+1)
		}
		if m.stats != nil {
			m.stats.roundSkips.Add(int64(len(names) - int(boolValue(winner >= 0))))
		}
		return out, winner
	}
	out, winner := m.inlineRound(names, variant, best, trial, upper, hot, first, runner)
	m.scores.record(key, winner+2)
	if trackSecond {
		m.scores.record(secondKey, runner.second+1)
	}
	return out, winner
}
