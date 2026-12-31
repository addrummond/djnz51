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
type spliceCache map[spliceKey]ir.Func

func inlineWith(p *ir.Program, cache spliceCache, record bool, keep ...string) (*ir.Program, []int) {
	var mainPC []int
	// Retaining every intermediate version of a growing caller can
	// consume quadratic space. Budget cached splices by input IR size.
	budget := 0
	// A splice moves each nested call into its caller without changing
	// its multiplicity. Keep stable indices until the final compaction
	// and follow merged callers instead of rescanning the whole program.
	callers := make(map[string]int, len(p.Funcs)) // index+1, or -1 for multiple sites
	owner := make([]int, len(p.Funcs))
	for j := range p.Funcs {
		owner[j] = j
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
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	type spliceState struct{ changed, private bool }
	edits := make([]spliceState, len(p.Funcs))
	changed := false
	for idx, original := range p.Funcs {
		site := callers[original.Name]
		if site <= 0 || semihostFunction(original, "__c2_trap") || slices.Contains(keep, original.Name) || original.Name == "main" ||
			original.Ret != ir.Void || len(original.Params) != 0 {
			continue
		}
		j := site - 1
		for owner[j] != j {
			owner[j] = owner[owner[j]]
			j = owner[j]
		}
		if j == idx {
			continue
		}
		caller, callee := q.Funcs[j], q.Funcs[idx]
		pc := slices.IndexFunc(caller.Code, func(i ir.Inst) bool { return i.Op == ir.OpCall && i.Name == callee.Name })
		if pc < 0 {
			continue
		}
		key := spliceKey{&caller.Code[pc], &callee.Code[0]}
		result, hit := cache[key]
		if !hit {
			result = spliceVoid(caller, pc, callee, edits[j].private)
			if record && len(result.Code) <= budget {
				budget -= len(result.Code)
				cache[key] = result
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
		owner[idx] = j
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
		if v.Origin == "" && caller.File != callee.File {
			v.Origin = callee.File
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
	caller.Code = code
	return caller
}
