package ir

import (
	"fmt"
	"maps"
	"slices"
)

// Evaluate specializes calls in a straight-line entry path. Unknown control
// flow ends the path. An unchanged tail must not branch back into it.
func (p *Program) Evaluate() (*Program, error) {
	e := newEvaluator(p)
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	q.Contributors = map[int][]int{}
	maps.Copy(q.Contributors, p.Contributors)
	e.result = &q
	changed := false
	failures := map[string]evalFailure{}
	facts := map[string][]MetadataFact{}
	for j := range q.Funcs {
		f := &q.Funcs[j]
		if !slices.ContainsFunc(f.Code, func(i Inst) bool { return i.Op == OpCall || i.Op == OpRequire || i.Op == OpMetadata }) {
			continue
		}
		for _, i := range f.Code {
			if i.Op == OpRequire || i.Op == OpMetadata {
				q.Required = true
			}
		}
		e.reason, e.assertion = "", ""
		e.pending = nil
		if f.Recursion == nil && e.rewrite(f) {
			if len(e.pending) > 0 {
				facts[f.Name] = e.pending
			}
			changed = true
		}
		failures[f.Name] = evalFailure{reason: e.reason, assertion: e.assertion}
	}
	if !q.Required && e.evaluateLoops(&q) {
		q.TracedLoops = true
		changed = true
	}
	if changed {
		q.Unused = slices.Clone(p.Unused)
		if err := q.reachable(nil); err != nil {
			return nil, err
		}
	}
	if q.Required {
		if err := e.checkRequirements(failures); err != nil {
			return nil, err
		}
	}
	if !changed {
		return p, nil
	}
	if err := q.mergeMetadata(facts); err != nil {
		return nil, err
	}
	q.pruneTables()
	if err := q.Verify(); err != nil {
		return nil, fmt.Errorf("evaluated IR: %w", err)
	}
	return &q, nil
}

func (q *Program) pruneTables() {
	used := map[string]bool{}
	for _, f := range q.Funcs {
		for _, i := range f.Code {
			used[i.Name] = true
			for _, base := range i.Bases {
				used[base] = true
			}
		}
	}
	q.retainTables(used)
}

func assertionDiagnostic(f *Func, i Inst, failed bool) string {
	what := "cannot establish compile-time assertion"
	if failed {
		what = "compile-time assertion failed"
	}
	if i.AssertionMessage() != "" {
		what += ": " + i.AssertionMessage()
	}
	return fmt.Sprintf("%s:%d: %s", f.SourceFile(i.Line), i.Line, what)
}

func (fail evalFailure) diagnostic(fallback string) string {
	if fail.assertion != "" {
		return fail.assertion
	}
	if fail.reason != "" {
		return fallback + " (" + fail.reason + ")"
	}
	return fallback
}

// Prefer the actual assertion reached at a call site. If evaluation stopped
// before reaching it, point to the pending check and explain why.
func (e *evaluator) checkRequirements(failures map[string]evalFailure) error {
	pending := map[string]string{}
	var first error
	for _, f := range e.result.Funcs {
		for _, i := range f.Code {
			if i.Op != OpRequire && i.Op != OpMetadata {
				continue
			}
			fallback := assertionDiagnostic(&f, i, false)
			if i.Op == OpMetadata {
				fallback = fmt.Sprintf("%s:%d: unresolved compile-time metadata %s.%s", f.SourceFile(i.Line), i.Line, i.Label().Schema, i.Label().Field)
			}
			reason := failures[f.Name].diagnostic(fallback)
			pending[f.Name] = reason
			if first == nil {
				first = fmt.Errorf("%s", reason)
			}
			break
		}
	}
	if first == nil {
		return nil
	}
	for changed := true; changed; {
		changed = false
		for _, f := range e.result.Funcs {
			if pending[f.Name] != "" {
				continue
			}
			for _, i := range f.Code {
				if i.Op == OpCall && pending[i.Name] != "" {
					pending[f.Name] = pending[i.Name]
					changed = true
					break
				}
			}
		}
	}
	for _, f := range e.result.Funcs {
		if len(f.Params) != 0 {
			continue
		}
		for _, fail := range e.failed[f.Name] {
			if reason := pending[fail.callee]; reason != "" {
				return fmt.Errorf("%s:%d: in call to %s: %s", f.SourceFile(fail.line), fail.line, fail.callee, fail.diagnostic(reason))
			}
		}
	}
	return first
}

func (e *evaluator) rewrite(f *Func) bool {
	mem := evalMemory{}
	vals := make([]evalValue, len(f.Temps))
	writes := map[string]bool{}
	// Carry builder call sites through local bytes and arithmetic into the
	// runtime stores. Source references are stable across cached line edits.
	sites := map[evalCell][]int{}
	refs := make([][]int, len(vals))
	contributions := map[int][]int{}
	code := slices.Clone(f.Code)
	temps := slices.Clone(f.Temps)
	extra := map[int][]Inst{}
	drop := make([]bool, len(code))
	changed := false
	pc := 0
	limit := len(code)
	for j, i := range code {
		if i.Op == OpJmp && i.Target <= j {
			limit = min(limit, i.Target)
		}
	}
	for ; pc < limit; pc++ {
		i := code[pc]
		x, y := evalInputs(i, vals)
		var r evalValue
		switch i.Op {
		case OpJmp, OpJz:
			next, ok := nextPC(i, pc, x)
			if !ok || next <= pc {
				goto tail
			}
			for k := pc; k < next; k++ {
				drop[k] = true
			}
			pc = next - 1
			continue
		case OpRet:
			for k := pc + 1; k < len(code); k++ {
				drop[k] = true
			}
			pc = len(code)
			goto tail
		case OpMetadata:
			e.caller = MetadataSource{}
			if !e.publish(f, i, vals) {
				return false
			}
			changed, drop[pc] = true, true
			continue
		case OpRequire:
			if !x.known || x.base != "" || x.bits == 0 {
				e.assertion = assertionDiagnostic(f, i, x.known && x.base == "")
				if !x.known && e.reason != "" {
					e.assertion += " (" + e.reason + ")"
				}
				return false
			}
			changed = true
			drop[pc] = true
			continue
		case OpCall:
			if len(mem) > 8192 || e.steps <= 0 {
				e.reason = "evaluation budget exceeded"
				goto tail
			}
			e.steps -= len(mem) / 8
			staged := maps.Clone(mem)
			e.reason = "unsupported operation or external state"
			var ok bool
			e.caller = e.location(f, i)
			r, ok = e.call(i, vals, staged, 1)
			if !ok {
				if seq, yes := e.specialize(i, vals, &temps, mem); yes {
					changed = true
					extra[pc], code[pc] = seq[:len(seq)-1], seq[len(seq)-1]
					if i.Dst < 0 {
						base := vals[i.Args[0]].base
						for j := 0; j < e.sizes[base]; j++ {
							contributions[i.Line] = mergeSites(contributions[i.Line], sites[evalCell{base, j}]...)
						}
					}
					continue
				}
				e.failed[f.Name] = append(e.failed[f.Name], evalFailure{i.Line, i.Name, e.reason, e.assertion})
				e.assertion = ""
				for k := range mem {
					if e.exposed[k.base] {
						delete(mem, k)
					}
				}
				continue
			}
			for k, b := range staged {
				if mem[k] != b {
					writes[k.base] = true
					sites[k] = mergeSites(sites[k], i.Line)
				}
			}
			mem = staged
			e.reason = ""
			if i.Dst >= 0 {
				refs[i.Dst] = []int{i.Line}
			}
			changed = true
			if i.Dst < 0 {
				drop[pc] = true
				continue
			}
		case OpStore, OpAStore, OpIndStore:
			n := f.Temps[i.X].Width()
			dest := e.address(i, x, y, n)
			if dest.known {
				mem.write(dest, n, x)
				for j := 0; j < n; j++ {
					sites[evalCell{dest.base, int(dest.bits) + j}] = slices.Clone(refs[i.X])
				}
			} else if i.Op != OpStore {
				clear(mem)
				clear(sites)
			} else if len(refs[i.X]) != 0 {
				contributions[i.Line] = mergeSites(contributions[i.Line], refs[i.X]...)
			}
			continue
		case OpAsm, OpAsmOut:
			clear(mem)
			continue
		case OpNop, OpParam:
			continue
		default:
			r = e.expression(f, i, x, y, mem)
			if i.Op == OpLoad || i.Op == OpALoad || i.Op == OpIndLoad {
				n := f.Temps[i.Dst].Width()
				if p := e.address(i, x, y, n); p.known && r.known {
					for j := 0; j < n; j++ {
						refs[i.Dst] = mergeSites(refs[i.Dst], sites[evalCell{p.base, int(p.bits) + j}]...)
					}
				}
			} else {
				i.operands(func(id *int) { refs[i.Dst] = mergeSites(refs[i.Dst], refs[*id]...) })
			}
		}
		vals[i.Dst] = r
		if r.known && r.base == "" && i.Op != OpConst {
			code[pc] = Inst{Op: OpConst, Dst: i.Dst, Value: r.bits, Line: i.Line, Origin: i.Origin, Optimization: i.Optimization}
		}
	}
tail:
	if !changed {
		return false
	}
	for _, i := range code[pc:] {
		if (i.Op == OpJz || i.Op == OpJmp) && i.Target < pc {
			return false
		}
	}
	if !e.eliminatePlan(f.Name, code, extra, drop, len(temps), writes) {
		return false
	}
	g, ok := e.result.rebuild(f, code, extra, drop, temps)
	if !ok {
		return false
	}
	// A read-modify-write instruction may inherit the source ID of the
	// load or arithmetic operation as well as that of the final store.
	for k := len(f.Code) - 1; k >= 0; k-- {
		i := &f.Code[k]
		if drop[k] {
			continue
		}
		if i.definesTemp() && len(refs[i.Dst]) > 0 {
			contributions[i.Line] = mergeSites(contributions[i.Line], refs[i.Dst]...)
			if i.Op != OpCall {
				i.operands(func(id *int) { refs[*id] = mergeSites(refs[*id], refs[i.Dst]...) })
			}
		}
	}
	maps.Copy(e.result.Contributors, contributions)
	*f = g
	return true
}

// rebuild remaps control flow and composes the original main instruction
// indices across successive rewrites. Leave the input intact on failure.
func (q *Program) rebuild(f *Func, code []Inst, extra map[int][]Inst, drop []bool, temps []Type) (Func, bool) {
	mapping := make([]int, len(code))
	out := make([]Inst, 0, len(code))
	for k, i := range code {
		mapping[k] = len(out)
		if !drop[k] {
			out = append(out, extra[k]...)
			out = append(out, i)
		}
	}
	for k, i := range out {
		if i.Op == OpJmp || i.Op == OpJz {
			out[k].Target = mapping[i.Target]
		}
	}
	g := *f
	g.Code = out
	g.Temps = temps
	g.Objects = slices.Clone(f.Objects)
	g.Locals = slices.Clone(f.Locals)
	if g.trimMapped(mapping) != nil {
		return Func{}, false
	}
	if f.Name == "main" {
		q.mapMain(mapping)
	}
	return g, true
}

func (i Inst) pureComputation() bool {
	switch i.Op {
	case OpConst, OpAddr, OpConv, OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpLt, OpGt, OpLe, OpGe, OpEq, OpNe, OpLookup, OpParam:
		return true
	}
	return false
}

// Eliminate stores only after checking all remaining references, including
// calls whose specialized array bases need no runtime pointer.
func (e *evaluator) eliminatePlan(owner string, code []Inst, extra map[int][]Inst, drop []bool, ntemps int, writes map[string]bool) bool {
	// Remove unused pure computations, then check that no modified local
	// needs materializing. An escaping address cancels the entire rewrite.
	used := make([]bool, ntemps)
	sweep := func() {
		clear(used)
		for k := len(code) - 1; k >= 0; k-- {
			if drop[k] {
				continue
			}
			i := &code[k]
			if i.definesTemp() && !used[i.Dst] && i.pureComputation() {
				drop[k] = true
				continue
			}
			i.operands(func(id *int) { used[*id] = true })
			for j := range extra[k] {
				extra[k][j].operands(func(id *int) { used[*id] = true })
			}
		}
	}
	sweep()
	live := map[string]bool{}
	for k, i := range code {
		if drop[k] {
			continue
		}
		switch i.Op {
		case OpAddr, OpLoad, OpALoad:
			live[e.objects[i.Name].base] = true
		case OpCall:
			for _, base := range i.Bases {
				live[e.objects[base].base] = true
			}
		}
	}
	for base := range writes {
		if live[base] {
			e.reason = "configuration storage escapes or has runtime uses"
			return false
		}
	}
	for k, i := range code {
		if i.Op == OpStore || i.Op == OpAStore {
			if o, ok := e.objects[i.Name]; ok && e.owners[o.base] == owner && !live[o.base] {
				drop[k] = true
			}
		}
	}
	sweep()
	return true
}

func mergeSites(dst []int, src ...int) []int {
	for _, id := range src {
		if id > 0 && !slices.Contains(dst, id) {
			dst = append(dst, id)
		}
	}
	return dst
}

func (q *Program) mapMain(mapping []int) {
	if q.MainMapping != nil {
		old := slices.Clone(q.MainMapping)
		for k, id := range old {
			old[k] = mapping[id]
		}
		mapping = old
	}
	q.MainMapping = mapping
}
