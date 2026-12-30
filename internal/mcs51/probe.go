package mcs51

import (
	"fmt"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/target"
)

// CompileProbe exposes individual candidates to the differential tests.
// In particular, a broken candidate must not be hidden by a smaller winner.
func CompileProbe(p *ir.Program, name string, fixed map[string]string) (Output, error) {
	var out Output
	var err error
	switch name {
	case "normal", "trial":
		return compileProgram(p, name == "trial")
	case "reverse":
		memo := &searchMemo{reverseSlots: true}
		out, err = memo.emitCandidate(p, false, fixed, nil, false, nil, 0, true, 0)
	case "baseline":
		out, err = (*searchMemo)(nil).emitProgram(p, false, nil, nil)
	case "registers":
		out, err = (*searchMemo)(nil).emitCandidate(p, false, nil, nil, false, nil, 0, true, 0)
	case "nested":
		q, pcs := inlineOnce(p)
		q, borrowed := borrowInputs(q)
		out, err = emitSearch(q, false, nil, nil, true, borrowed, 2*outlinePasses)
		if err == nil {
			remapMain(out, pcs)
		}
	case "DATA", "IDATA", "XDATA", "seeded":
		if len(fixed) == 0 {
			return Output{}, fmt.Errorf("missing test placement")
		}
		if name == "seeded" {
			out, err = (*searchMemo)(nil).emitCandidate(p, false, fixed, nil, false, nil, 0, true, 0)
		} else {
			return compilePlaced(p, false, fixed)
		}
	default:
		return Output{}, fmt.Errorf("unknown probe %q", name)
	}
	if err == nil {
		err = out.CheckFlash()
	}
	return out, err
}

// ProbeCandidate holds the target and input IR fixed while varying the
// passes applied to a single candidate. The caller supplies target-model IR.
func ProbeCandidate(p *ir.Program, t target.Profile, mode string) (Output, error) {
	memo := &searchMemo{target: t}
	var fixed map[string]string
	var regs, inline bool
	extra := 0
	switch mode {
	case "baseline":
	case "registers":
		regs = true
	case "inline":
		inline = true
	case "nested":
		regs = true
		inline = true
		extra = 2 * outlinePasses
	case "plain":
		memo.skipPeephole = true
		memo.skipOutline = true
	case "no-peephole":
		memo.skipPeephole = true
	case "no-outline":
		memo.skipOutline = true
	case "DATA", "IDATA", "XDATA":
		fixed = map[string]string{"seen": mode}
	default:
		return Output{}, fmt.Errorf("unknown candidate %q", mode)
	}
	var pcs []int
	if inline {
		p, pcs = inlineOnce(p)
	}
	out, err := memo.emitCandidate(p, false, fixed, nil, extra > 0, nil, extra, regs, 0)
	if err == nil && inline {
		remapMain(out, pcs)
	}
	return out, err
}
