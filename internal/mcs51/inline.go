package mcs51

import (
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
)

// inlineOnce removes single-call-site void helpers. Arguments and return
// values would need storage across the callee's basic blocks, so leave those
// calls to the ABI. The caller chooses between whole images after layout.
// The second result maps original main PCs to the new instruction indices.
func inlineOnce(p *ir.Program) (*ir.Program, []int) {
	return inlineExcept(p, "")
}

func inlineExcept(p *ir.Program, keep ...string) (*ir.Program, []int) {
	return inlineWith(p, nil, false, keep...)
}

// The search starts every exclusion from the same immutable program.
// Cached versions have immutable instruction slices. A worker may grow
// its own private caller in place once it diverges from the cached path.
// Only the initial pass records results. Workers share a read-only map.
type spliceKey struct{ call, body *ir.Inst }
type spliceCache map[spliceKey]spliceEntry
type spliceEntry struct {
	result ir.Func
	bodies []*ir.Inst
	pcs    []int
}

// A group has a single cache entry per input caller. Exclusions can
// change the group or any nested expansion, so check every body in order.
func (e *spliceEntry) matches(funcs []ir.Func, group []int) bool {
	if len(e.bodies) != len(group) {
		return false
	}
	for j, k := range group {
		if e.bodies[j] != &funcs[k].Code[0] {
			return false
		}
	}
	return true
}

func inlineWith(p *ir.Program, cache spliceCache, record bool, keep ...string) (*ir.Program, []int) {
	return planSplices(p).apply(cache, record, keep...)
}

// Exclusions change which calls survive, but each substitution preserves
// the multiplicity of calls in its body. Index their original owners once.
type splicePlan struct {
	p      *ir.Program
	caller []int
	budget int
}

func planSplices(p *ir.Program) splicePlan {
	budget := 0
	// A splice moves each nested call into its caller without changing
	// its multiplicity. Keep stable indices until the final compaction
	// and follow merged callers instead of rescanning the whole program.
	callers := make(map[string]int, len(p.Funcs)) // index+1, or -1 for multiple sites
	for j := range p.Funcs {
		code := p.Funcs[j].Code
		budget += len(code)
		for k := range code {
			if code[k].Op == ir.OpCall {
				name := code[k].Name
				if callers[name] == 0 {
					callers[name] = j + 1
				} else {
					callers[name] = -1
				}
			}
		}
	}
	plan := splicePlan{p: p, caller: make([]int, len(p.Funcs)), budget: budget}
	for j, f := range p.Funcs {
		if site := callers[f.Name]; site > 0 && f.Name != "main" && f.Ret == ir.Void && len(f.Params) == 0 && !semihostFunction(f, "__c2_trap") {
			plan.caller[j] = site
		}
	}
	return plan
}

func (plan splicePlan) apply(cache spliceCache, record bool, keep ...string) (*ir.Program, []int) {
	p, budget := plan.p, plan.budget
	var mainPC []int
	owner := make([]int, len(p.Funcs))
	eligible := make([]int, 0, len(p.Funcs))
	for idx, site := range plan.caller {
		owner[idx] = idx
		if site > 0 && !slices.Contains(keep, p.Funcs[idx].Name) {
			eligible = append(eligible, idx)
		}
	}
	if len(eligible) == 0 {
		return p, nil
	}
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	type spliceState struct{ changed, private bool }
	edits := make([]spliceState, len(p.Funcs))
	changed := false
	// Edits to independent callers commute. Accumulate each caller's
	// substitutions in visitation order until another splice needs its
	// expanded body or a call site introduced by one of its children.
	pending := make([][]int, len(p.Funcs))
	queued := make([]bool, len(p.Funcs))
	flush := func(j int) {
		group := pending[j]
		if len(group) == 0 {
			return
		}
		pending[j] = nil
		for _, k := range group {
			queued[k] = false
		}
		if len(group) > 1 {
			key := spliceKey{call: &q.Funcs[j].Code[0]}
			entry := cache[key]
			shared := entry.matches(q.Funcs, group)
			if !shared {
				entry.result, entry.pcs = spliceSiblings(q.Funcs[j], q.Funcs, group)
				if record && len(entry.result.Code) <= budget {
					budget -= len(entry.result.Code)
					entry.bodies = make([]*ir.Inst, len(group))
					for n, k := range group {
						entry.bodies[n] = &q.Funcs[k].Code[0]
					}
					cache[key] = entry
					shared = true
				}
			}
			result, pcs := entry.result, entry.pcs
			if result.Name == "main" {
				if mainPC == nil {
					mainPC = pcs
					if shared {
						mainPC = slices.Clone(pcs)
					}
				} else {
					for k, old := range mainPC {
						mainPC[k] = pcs[old]
					}
				}
			}
			edits[j] = spliceState{true, !shared}
			q.Funcs[j] = result
			changed = true
			return
		}
		idx := group[0]
		caller, callee := q.Funcs[j], q.Funcs[idx]
		pc := -1
		for k := range caller.Code {
			if caller.Code[k].Op == ir.OpCall && caller.Code[k].Name == callee.Name {
				pc = k
				break
			}
		}
		if pc < 0 {
			owner[idx] = idx
			return
		}
		key := spliceKey{&caller.Code[pc], &callee.Code[0]}
		entry, hit := cache[key]
		result := entry.result
		if !hit {
			result = spliceVoid(caller, pc, callee, edits[j].private)
			if record && len(result.Code) <= budget {
				budget -= len(result.Code)
				cache[key] = spliceEntry{result: result}
			}
		}
		changed = true
		edits[j] = spliceState{true, !record && !hit}
		q.Funcs[j] = result
		if caller.Name == "main" {
			if mainPC == nil {
				mainPC = make([]int, len(caller.Code))
				for k := range mainPC {
					mainPC[k] = k
				}
			}
			for k, old := range mainPC {
				if old > pc {
					mainPC[k] += len(q.Funcs[j].Code) - len(caller.Code)
				}
			}
		}
	}
	for _, idx := range eligible {
		site := plan.caller[idx] - 1
		j := site
		for owner[j] != j && !queued[j] {
			j = owner[j]
		}
		// Stop at the first pending substitution. Its destination cannot
		// itself be pending, since each caller is flushed before it moves.
		if queued[j] {
			j = owner[j]
			flush(j)
		}
		owner[site] = j
		if idx == j {
			continue
		}
		flush(idx)
		pending[j] = append(pending[j], idx)
		queued[idx] = true
		owner[idx] = j
	}
	for j := range pending {
		flush(j)
	}
	if !changed {
		return p, nil
	}
	kept := q.Funcs[:0]
	for i := range q.Funcs {
		if owner[i] == i {
			edits[len(kept)] = edits[i]
			kept = append(kept, q.Funcs[i])
		}
	}
	clear(q.Funcs[len(kept):])
	q.Funcs = kept
	// Repair only the final splices. Intermediate bodies in the cache
	// stay immutable and a nested expansion can share one spill pool.
	for j := range q.Funcs {
		f := &q.Funcs[j]
		if !edits[j].changed {
			continue
		}
		if mapping := f.RepairLifetimes(); mapping != nil && f.Name == "main" {
			for k, pc := range mainPC {
				mainPC[k] = mapping[pc]
			}
		}
	}
	if q.Verify() != nil {
		return p, nil
	}
	return &q, mainPC
}

func spliceVoid(caller ir.Func, pc int, callee ir.Func, private bool) ir.Func {
	region := caller.Code[pc].Region
	body := callee.Code
	if body[len(body)-1].Op == ir.OpRet {
		body = body[:len(body)-1]
	}
	delta := len(body) - 1
	resume := pc + len(body)
	base := len(caller.Temps)
	caller.Objects = slices.Concat(caller.Objects, callee.Objects)
	caller.Locals = slices.Concat(caller.Locals, callee.Locals)
	caller.Temps = slices.Concat(caller.Temps, callee.Temps)
	// Shift the suffix in bulk. Only original caller branches need
	// adjusting, including jumps to the continuation of an empty body.
	var code []ir.Inst
	if private {
		code = slices.Replace(caller.Code, pc, pc+1, body...)
	} else {
		code = slices.Concat(caller.Code[:pc], body, caller.Code[pc+1:])
	}
	for k := range code {
		if k >= pc && k < resume {
			continue
		}
		i := &code[k]
		if (i.Op == ir.OpJmp || i.Op == ir.OpJz) && i.Target > pc {
			i.Target += delta
		}
	}
	rewriteSplice(code, pc, resume, base, region, caller.File, callee.File)
	caller.Code = code
	return caller
}

func rewriteSplice(code []ir.Inst, pc, resume, base int, region *ir.SpeedRegion, callerFile, calleeFile string) {
	for k := pc; k < resume; k++ {
		v := code[k]
		switch v.Op {
		case ir.OpRet:
			v = ir.Inst{Op: ir.OpJmp, Target: resume, Line: v.Line, Origin: v.Origin}
		case ir.OpJmp, ir.OpJz:
			v.Target += pc
		}
		if v.Region == nil {
			v.Region = region
		}
		if v.Origin == "" && callerFile != calleeFile {
			v.Origin = calleeFile
		}
		if v.Dst >= 0 {
			v.Dst += base
		}
		if v.X >= 0 {
			v.X += base
		}
		if v.Y >= 0 {
			v.Y += base
		}
		v.Args = slices.Clone(v.Args)
		for n := range v.Args {
			v.Args[n] += base
		}
		code[k] = v
	}
}

// Assign temporaries, objects and locals in callee visitation order, but
// copy instructions in caller order. A prefix map translates every branch
// target and main PC once, even across consecutive empty expansions.
func spliceSiblings(caller ir.Func, funcs []ir.Func, group []int) (ir.Func, []int) {
	type expansion struct{ index, base, length int }
	byName := make(map[string]expansion, len(group))
	nt, no, nl := len(caller.Temps), len(caller.Objects), len(caller.Locals)
	for _, idx := range group {
		f := &funcs[idx]
		n := len(f.Code)
		if f.Code[n-1].Op == ir.OpRet {
			n--
		}
		byName[f.Name] = expansion{idx, nt, n}
		nt += len(f.Temps)
		no += len(f.Objects)
		nl += len(f.Locals)
	}
	pcs := make([]int, len(caller.Code)+1)
	size := 0
	for pc := range caller.Code {
		pcs[pc] = size
		i := &caller.Code[pc]
		if i.Op == ir.OpCall {
			if x, ok := byName[i.Name]; ok {
				size += x.length
				continue
			}
		}
		size++
	}
	pcs[len(caller.Code)] = size
	caller.Temps = append(slices.Grow([]ir.Type(nil), nt), caller.Temps...)
	caller.Objects = append(slices.Grow([]ir.Object(nil), no), caller.Objects...)
	caller.Locals = append(slices.Grow([]ir.Global(nil), nl), caller.Locals...)
	for _, idx := range group {
		f := &funcs[idx]
		caller.Temps = append(caller.Temps, f.Temps...)
		caller.Objects = append(caller.Objects, f.Objects...)
		caller.Locals = append(caller.Locals, f.Locals...)
	}
	code := make([]ir.Inst, size)
	for pc, i := range caller.Code {
		start := pcs[pc]
		if i.Op == ir.OpCall {
			if x, ok := byName[i.Name]; ok {
				f := &funcs[x.index]
				copy(code[start:], f.Code[:x.length])
				rewriteSplice(code, start, pcs[pc+1], x.base, i.Region, caller.File, f.File)
				continue
			}
		}
		if i.Op == ir.OpJmp || i.Op == ir.OpJz {
			i.Target = pcs[i.Target]
		}
		code[start] = i
	}
	caller.Code = code
	return caller, pcs[:len(pcs)-1]
}
