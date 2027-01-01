package mcs51

import (
	"maps"
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
)

// Bank zero belongs to the foreground. Each priority can either save
// its clobbered registers in bank zero or own a separate bank.
type bankPlan map[int]int

func (b bankPlan) count() int {
	n := 1
	for _, bank := range b {
		n = max(n, bank+1)
	}
	return n
}

func saveBudget(bank int) int {
	if bank != 0 {
		return len(savedRegisters) - 8
	}
	return len(savedRegisters)
}

// Reprice the winning call graph with each useful bank assignment.
// Re-run RAM placement so spills, bit storage and stack placement are
// reflected in the linked image. Keep the unbanked layout on a tie.
func (memo *searchMemo) refineLayout(p *ir.Program, best Output, trial bool, hot hotSet) Output {
	useful := map[int]bool{}
	for _, irq := range best.Map.Interrupts {
		for _, r := range irq.Saved {
			if r < 8 {
				useful[irq.Priority] = true
			}
		}
	}
	if len(useful) == 0 && len(best.Image) <= 2048 {
		return best
	}
	var keep []string
	for _, f := range p.Funcs {
		if _, ok := best.Map.Frames[f.Name]; ok {
			keep = append(keep, f.Name)
		}
	}
	source, pcs := inlineExcept(p, keep...)
	q, borrowed := borrowInputs(source)
	upper, extra := best.Map.StackBase != 0, best.Map.HelperStack
	// Each assignment starts from the same unbanked placement. The
	// enumerator mutates its map, so snapshot it before launching a trial.
	type bankTrial struct {
		banks bankPlan
		out   Output
		err   error
	}
	var choices []bankTrial
	visitBankPlans(slices.Sorted(maps.Keys(useful)), func(b bankPlan) {
		choices = append(choices, bankTrial{banks: maps.Clone(b)})
	})
	var selected bankPlan
	limit := candidateLimit(best, 0, -1)
	memo.parallel(len(choices), len(choices), func(i int) {
		c := &choices[i]
		c.out, c.err = memo.emitBanked(q, trial, nil, hot, upper, borrowed, extra, true, limit, c.banks)
	})
	for _, c := range choices {
		if c.err == nil && compareImages(c.out, best) < 0 {
			recordInline(c.out, source, pcs)
			selected, best = c.banks, c.out
		}
	}
	// Only pay for additional page searches on the selected graph and
	// bank plan. Keep their results separate from ordinary trial layouts
	// so cache hits cannot change which inlining choices get explored.
	if len(best.Image) > 2048 {
		final := &searchMemo{parent: memo, refineSize: len(best.Image)}
		if memo != nil {
			final.deferWordArithmetic = memo.deferWordArithmetic
			final.stats = memo.stats
			final.target, final.listing = memo.target, memo.listing
		}
		opt, err := final.emitBanked(q, trial, nil, hot, upper, borrowed, extra, true, 0, selected)
		if err == nil && compareImages(opt, best) < 0 {
			recordInline(opt, source, pcs)
			return opt
		}
	}
	return best
}

// Enumerate subsets in increasing RAM cost. Allocate consecutively from
// bank 1, so the first banked level needs just one SETB. Once two levels
// have private banks either select bit can be live at higher entries.
// Any remaining levels use normal saves in bank 0.
func visitBankPlans(levels []int, visit func(bankPlan)) {
	b := bankPlan{}
	var choose func(int, int, int)
	choose = func(first, bank, left int) {
		if left == 0 {
			visit(b)
			return
		}
		for i := first; i <= len(levels)-left; i++ {
			b[levels[i]] = bank
			choose(i+1, bank+1, left-1)
			delete(b, levels[i])
		}
	}
	for n := 1; n <= min(3, len(levels)); n++ {
		choose(0, 1, n)
	}
}

// IR verification guarantees disjoint call graphs. Apply the same
// convention to every callee, including specialized copies.
func functionBanks(p *ir.Program, irqs []Interrupt) map[string]int {
	calls := map[string][]string{}
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			if i.Op == ir.OpCall {
				calls[f.Name] = append(calls[f.Name], i.Name)
			}
		}
	}
	owners := map[string]int{}
	var visit func(string, int)
	visit = func(name string, bank int) {
		if bank == 0 || owners[name] != 0 {
			return
		}
		owners[name] = bank
		for _, child := range calls[name] {
			visit(child, bank)
		}
	}
	for _, irq := range irqs {
		visit(irq.Handler, irq.Bank)
	}
	return owners
}

// A C store, including an inline assembly output bound to an SFR,
// can overwrite RS0 or RS1. Keep such handlers on the baseline ABI.
func writesBankSelect(p *ir.Program, owners map[string]int) bool {
	for _, f := range p.Funcs {
		if owners[f.Name] == 0 {
			continue
		}
		for _, i := range f.Code {
			if i.Op != ir.OpStore {
				continue
			}
			r, ok := p.Registers[i.Name]
			if !ok {
				continue
			}
			if r.Bit {
				if r.Address == 0xd3 || r.Address == 0xd4 {
					return true
				}
			} else if r.Address <= 0xd0 && r.Address+r.Type.Width() > 0xd0 {
				return true
			}
		}
	}
	return false
}

// Register opcodes (including DJNZ on R0..R7) follow PSW automatically. Direct aliases of R0..R7
// need a physical address, including moves staging inline asm operands.
// Relocate after register optimization and before sharing instruction
// sequences. Clone operands since ABI candidates can share their slices.
func relocateBank(a *Asm, owners map[string]int) {
	bank := 0
	end := ""
	for j := range a.nodes {
		n := &a.nodes[j]
		if n.kind == labelNode {
			if b := owners[n.label]; b != 0 {
				bank, end = b, "@end."+n.label
			} else if n.label == end {
				bank = 0
			}
			continue
		}
		if bank == 0 {
			continue
		}
		var mask int
		switch n.op {
		case opMOVDD:
			mask = 3
		case opMOVRD:
			mask = 2
		case opMOVDR, opMOVDI, opMOVAD, opMOVDA, opADD, opADDC, opSUBB, opANL, opORL, opXRL, opINC, opDEC, opANLDI, opORLDI, opXRLDI, opMOVDAtR0, opMOVAtR0D, opMOVAtR1D:
			mask = 1
		}
		for k, x := range n.args {
			if mask&(1<<k) != 0 && x >= 0 && x < 8 {
				n.args = slices.Clone(n.args)
				n.args[k] += bank * 8
			}
		}
	}
}
