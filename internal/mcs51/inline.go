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
	count := map[string]int{}
	for _, f := range p.Funcs {
		budget += len(f.Code)
		for _, i := range f.Code {
			if i.Op == ir.OpCall {
				count[i.Name]++
			}
		}
	}
	// Each splice preserves the number of references to every other
	// function, including calls inside the transplanted body.
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	private := map[string]bool{}
	for _, original := range p.Funcs {
		if semihostFunction(original, "__c2_trap") || slices.Contains(keep, original.Name) || original.Name == "main" || count[original.Name] != 1 ||
			original.Ret != ir.Void || len(original.Params) != 0 {
			continue
		}
		idx := slices.IndexFunc(q.Funcs, func(f ir.Func) bool { return f.Name == original.Name })
		callee := q.Funcs[idx]
		for j, caller := range q.Funcs {
			pc := slices.IndexFunc(caller.Code, func(i ir.Inst) bool {
				return i.Op == ir.OpCall && i.Name == callee.Name
			})
			if pc < 0 || idx == j {
				continue
			}
			key := spliceKey{&caller.Code[pc], &callee.Code[0]}
			result, hit := cache[key]
			if !hit {
				result = spliceVoid(caller, pc, callee, private[caller.Name])
				if record && len(result.Code) <= budget {
					budget -= len(result.Code)
					cache[key] = result
				}
			}
			private[caller.Name] = !record && !hit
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
			q.Funcs = slices.Delete(q.Funcs, idx, idx+1)
			break
		}
	}
	if len(private) == 0 {
		return p, nil
	}
	// Repair only the final splices. Intermediate bodies in the cache
	// stay immutable and a nested expansion can share one spill pool.
	for j := range q.Funcs {
		f := &q.Funcs[j]
		if _, changed := private[f.Name]; !changed {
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
