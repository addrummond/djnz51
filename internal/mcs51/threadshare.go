package mcs51

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/ir"
)

// Removing a branch can expose an unused argument or an available
// table read. Compare the combined rewrite with the original layout,
// including any spills and the cost of sharing frames across threads.
func (memo *searchMemo) measureThreadProgram(p *ir.Program, trial bool) (Output, error) {
	out, err := memo.searchThreads(p, trial)
	if err == nil && !fitsFlash(out) {
		// Retry only on overflow, so the usual build pays for one search.
		if j := hotTickIndex(p); j >= 0 {
			compact := *p
			compact.Funcs = slices.Clone(p.Funcs)
			compact.Funcs[j].Hot = 1
			return memo.searchThreads(&compact, trial)
		}
	}
	return out, err
}

func (memo *searchMemo) searchThreads(p *ir.Program, trial bool) (Output, error) {
	build := func(t *ir.Program) (Output, error) { return memo.measureThreads(t, trial) }
	type candidate struct {
		program  *ir.Program
		mappings [][]int
		out      Output
		err      error
	}
	choices := []candidate{{program: p}}
	try := func(q *ir.Program, mappings ...[]int) {
		choices = append(choices, candidate{program: q, mappings: mappings})
	}
	bits, fail := p.PropagateBits()
	if fail != nil {
		return Output{}, fail
	}
	compact := bits.ByteArguments()
	reused, pcs := compact.ReuseValues()
	if reused != p {
		try(reused, pcs, compact.MainMapping)
	}

	specialized, fail := p.ThreadFacts()
	if fail != nil {
		return Output{}, fail
	}
	optimize := func(specialized *ir.Program) {
		compact := specialized.OptimizeLoopValues().ByteArguments()
		reused, pcs := compact.ReuseValues()
		if reused != p {
			try(reused, pcs, compact.MainMapping)
		}
		forwarded, mapping := reused.ForwardPrivateValues()
		if forwarded != reused {
			try(forwarded, mapping, pcs, compact.MainMapping)
		}
		if arrays := forwarded.ThreadArrayArguments(); arrays != forwarded {
			try(arrays, arrays.MainMapping, mapping, pcs, compact.MainMapping)
		}
	}
	optimize(specialized)
	if fields, fail := specialized.FoldFields(); fail != nil {
		return Output{}, fail
	} else if fields != specialized {
		optimize(fields)
	}
	if memo != nil {
		memo.prepareRoots(p)
	}
	// Search independent variants concurrently, then break ties in source
	// order. Only the winner needs its main instruction numbers restored.
	memo.parallel(len(choices), len(choices), func(i int) {
		c := &choices[i]
		c.out, c.err = sizeRecursion(c.program, build)
	})
	best := &choices[0]
	for i := 1; i < len(choices); i++ {
		c := &choices[i]
		if c.err == nil && (best.err != nil || compareImages(c.out, best.out) < 0) {
			best = c
		}
	}
	for _, mapping := range best.mappings {
		remapMain(best.out, mapping)
	}
	return best.out, best.err
}

// Threaded programs use a separate search from measureStorage. Compare
// folded arithmetic here too, before deciding which frames to share.
func (memo *searchMemo) measureThreads(p *ir.Program, trial bool) (Output, error) {
	base, err := memo.threadVariants(p, trial)
	if folded, pcs := p.FoldConstants(); folded != p {
		opt, fail := memo.threadVariants(folded, trial)
		if fail == nil && (err != nil || compareImages(opt, base) < 0) {
			remapMain(opt, pcs)
			return opt, nil
		}
	}
	return base, err
}

// Compare complete linked images. The permanent-frame candidate needs
// no extra XDATA or copy loops and remains available under RAM pressure.
func (memo *searchMemo) threadVariants(p *ir.Program, trial bool) (Output, error) {
	var best Output
	var err error
	try := func(program *ir.Program, pcs []int) {
		limit := candidateLimit(best, 0, 0)
		out, fail := memo.emitCandidate(program, trial, nil, nil, true, nil, 0, true, limit)
		if fail != nil {
			if err == nil {
				err = fail
			}
			return
		}
		if compareImages(out, best) < 0 {
			remapMain(out, pcs)
			best = out
		}
	}
	variants := func(t *ir.Program, pcs []int) {
		try(t, pcs)
		shared := shareThreadCode(t, false)
		if shared != t {
			try(shared, pcs)
		}
		// Merging through a lock can enlarge the XDATA image, so keep
		// the more conservative candidate available on small devices.
		if more := shareThreadCode(t, true); more != t && !reflect.DeepEqual(more.Funcs, shared.Funcs) {
			try(more, pcs)
		}
	}
	variants(p, nil)
	if inlined, pcs := inlineOnce(p); inlined != p {
		variants(inlined, pcs)
	}
	if best.Image == nil && best.probe == nil {
		try(swapThreadFrames(p), nil)
	}
	if best.Image == nil && best.probe == nil {
		return Output{}, err
	}
	return best, nil
}

// Swap disjoint thread graphs through a common DATA window. Addressable
// objects need a stable home even when a different thread holds the CPU.
func swapThreadFrames(p *ir.Program) *ir.Program {
	exposed := map[string]bool{}
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			if i.Op == ir.OpAddr {
				exposed[i.Name] = true
			}
			for _, b := range i.Bases {
				exposed[b] = true
			}
		}
	}
	selected := map[int]map[string]bool{}
	for j, f := range p.Funcs {
		for _, o := range f.Objects {
			if exposed[o.Name] || slices.ContainsFunc(o.Members, func(n string) bool { return exposed[n] }) {
				for _, n := range o.Members {
					exposed[n] = true
				}
			}
		}
		for _, l := range f.Locals {
			if exposed[l.Name] {
				selected[j] = exposed
				break
			}
		}
	}
	q := liftLocals(p, selected)
	q.SwapThreadFrames = true
	return q
}

// Merge matching thread specializations bottom up, after all IR passes
// that assume disjoint roots. A shared callee can only call other shared
// bodies. Interrupt handlers never participate in the scheduler's swap.
func shareThreadCode(p *ir.Program, allowBarriers bool) *ir.Program {
	index := map[string]int{}
	for j, f := range p.Funcs {
		index[f.Name] = j
	}
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	stable := map[string]bool{}
	for _, g := range p.Globals {
		stable[g.Name] = true
	}
	for _, t := range p.Tables {
		stable[t.Name] = true
	}
	owners := map[string]string{}
	replace := map[string]string{}
	groups := map[string][]int{}
	var visit func(string, string)
	visit = func(name, root string) {
		if owners[name] != "" {
			return
		}
		owners[name] = root
		j := index[name]
		f := &q.Funcs[j]
		copied := false
		for pc, i := range f.Code {
			if i.Op != ir.OpCall {
				continue
			}
			visit(i.Name, root)
			if r := replace[i.Name]; r != "" {
				if !copied {
					f.Code = slices.Clone(f.Code)
					copied = true
				}
				f.Code[pc].Name = r
			}
		}
		if name == root || f.Recursion != nil || f.HasHotAttribute() {
			return
		}
		key, _, _ := strings.Cut(name, ".irq")
		for _, k := range groups[key] {
			other := &q.Funcs[k]
			if owners[other.Name] != root && sameThreadBody(*other, *f, allowBarriers, stable) {
				replace[name] = other.Name
				other.SharedFrame = true
				return
			}
		}
		groups[key] = append(groups[key], j)
	}
	visit("main", "main")
	for _, root := range p.ThreadRoots {
		visit(root, root)
	}
	if len(replace) == 0 {
		return p
	}
	q.Funcs = slices.DeleteFunc(q.Funcs, func(f ir.Func) bool { return replace[f.Name] != "" })
	return &q
}

// Only private names may differ. In particular, a reference to TLS or a
// different specialized base must keep its own code. Addresses into the
// swapped window must never be observable by another thread.
func sameThreadBody(a, b ir.Func, allowBarriers bool, stable map[string]bool) bool {
	if a.Ret != b.Ret || !slices.Equal(a.Params, b.Params) || !slices.Equal(a.Temps, b.Temps) ||
		len(a.Code) != len(b.Code) || len(a.Locals) != len(b.Locals) || len(a.Objects) != len(b.Objects) {
		return false
	}
	names := map[string]string{}
	for j, l := range b.Locals {
		r := a.Locals[j]
		if l.Type != r.Type || l.Volatile != r.Volatile {
			return false
		}
		names[l.Name] = r.Name
	}
	for j, o := range b.Objects {
		r := a.Objects[j]
		names[o.Name] = r.Name
		o.Name = r.Name
		o.Members = slices.Clone(o.Members)
		for k, m := range o.Members {
			o.Members[k] = names[m]
		}
		if !reflect.DeepEqual(o, r) {
			return false
		}
	}
	for pc, i := range b.Code {
		// Compiler-generated barriers and scheduler locks use registers and
		// EA only. Compare the complete blocks, including operand bindings.
		if i.Op == ir.OpAsm && !semihostFunction(b, "__c2_trap") {
			schedulerLock := i.Origin == "" && filepath.Base(b.File) == "<scheduler>" && filepath.Base(a.File) == "<scheduler>"
			if !allowBarriers || (i.Atomic == nil && !schedulerLock) {
				return false
			}
		}
		// Identical static addresses survive a frame exchange. Check
		// before renaming so an automatic address can never match.
		if i.Op == ir.OpAddr && !stable[i.Name] || i.Region != nil {
			return false
		}
		for _, base := range i.Bases {
			if names[base] != "" {
				return false
			}
		}
		if n := names[i.Name]; n != "" {
			i.Name = n
		}
		// Listings give each clone distinct source row IDs.
		i.Line = a.Code[pc].Line
		if !reflect.DeepEqual(i, a.Code[pc]) {
			return false
		}
	}
	return true
}
