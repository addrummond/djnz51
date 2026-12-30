package ir

import "slices"

// InlineValues joins straight-line helpers with their sole caller. Specializing
// an array argument and expanding a loop can leave just a sequence of loads
// from the caller's array. In the joined block those loads can consume the
// original values directly, without allocating the array.
func (p *Program) InlineValues() *Program {
	uses := map[string]int{}
	defs := map[string]Func{}
	for _, f := range p.Funcs {
		defs[f.Name] = f
		for _, i := range f.Code {
			if i.Op == OpCall {
				uses[i.Name]++
			}
		}
	}
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	inlined := map[string]bool{}
	joined := map[string]bool{}
	// Expand from the leaves so each callee retains a single set of locals.
	done := map[string]bool{}
	var expand func(string) Func
	expand = func(name string) Func {
		f := defs[name]
		if done[name] || f.Recursion != nil || f.HasHotAttribute() {
			return f
		}
		done[name] = true
		if name != "main" {
			f = q.removeEmptyBranches(f)
		}
		var code []Inst
		var mapping []int
		for pc, call := range f.Code {
			if mapping != nil {
				mapping[pc] = len(code)
			}
			if call.Op == OpCall && uses[call.Name] == 1 {
				g := expand(call.Name)
				if valueHelper(g, call) {
					joined[name] = true
					inlined[g.Name] = true
					if mapping == nil {
						mapping = make([]int, len(f.Code))
						for k := range pc + 1 {
							mapping[k] = k
						}
						code = slices.Clone(f.Code[:pc])
						f.Temps = slices.Clip(f.Temps)
						f.Locals = slices.Clip(f.Locals)
					}
					f.Locals = append(f.Locals, g.Locals...)
					body, ids := f.copyBody(g, g.Code[:len(g.Code)-1], call.Args, "", 0)
					for j := range body {
						if body[j].Region == nil {
							body[j].Region = call.Region
						}
					}
					code = append(code, body...)
					if call.Dst >= 0 {
						ret := g.Code[len(g.Code)-1]
						code = append(code, Inst{Op: OpConv, X: ids[ret.X], Dst: call.Dst, Region: call.Region, Origin: call.Origin, Line: call.Line})
					}
					continue
				}
			}
			if mapping != nil {
				code = append(code, call)
			}
		}
		if mapping != nil {
			for k, i := range code {
				if i.Op == OpJmp || i.Op == OpJz {
					code[k].Target = mapping[i.Target]
				}
			}
			f.Code = code
			if name == "main" {
				q.mapMain(mapping)
			}
		}
		defs[name] = f
		return f
	}
	for j, f := range q.Funcs {
		q.Funcs[j] = expand(f.Name)
	}
	if len(inlined) == 0 {
		return p
	}
	q.Funcs = slices.DeleteFunc(q.Funcs, func(f Func) bool { return inlined[f.Name] })
	e := newEvaluator(&q)
	for j := range q.Funcs {
		f := &q.Funcs[j]
		if joined[f.Name] {
			e.forwardLocals(&q, f)
		}
	}
	if q.Verify() != nil {
		return p
	}
	return &q
}

// A folded conditional may leave a branch and a jump to the same
// continuation. Preserve the condition's effects and drop both transfers.
func (q *Program) removeEmptyBranches(f Func) Func {
	var drop []bool
	for pc, i := range f.Code {
		if i.Op != OpJmp && i.Op != OpJz {
			continue
		}
		if i.Target != pc+1 {
			if i.Op != OpJz || i.Target != pc+2 || f.Code[pc+1].Op != OpJmp || f.Code[pc+1].Target != i.Target {
				continue
			}
		}
		if drop == nil {
			drop = make([]bool, len(f.Code))
		}
		drop[pc] = true
	}
	if drop != nil {
		if g, ok := q.rebuild(&f, f.Code, nil, drop, f.Temps); ok {
			return g
		}
	}
	return f
}

func valueHelper(f Func, call Inst) bool {
	if f.HasHotAttribute() || f.Recursion != nil || len(f.Objects) > 0 || len(f.Code) == 0 {
		return false
	}
	if len(f.Params) == 0 && f.Ret == Void || f.Code[len(f.Code)-1].Op != OpRet {
		return false
	}
	// A specialized reader exposes stores in the caller, even without
	// an inline hint. A pure conversion needs no separate ABI either.
	// For multi-byte results, passing arguments and returning the value can
	// cost more than the calculation. Try scalar arithmetic across units too.
	wide := len(f.Params) > 0 && f.Ret.Width() > 1
	reader, conversion := false, len(f.Params) == 1 && f.Ret != Void
	for _, i := range f.Code[:len(f.Code)-1] {
		switch i.Op {
		case OpJmp, OpJz, OpRet, OpAsm, OpAsmOut, OpRequire, OpMetadata:
			return false
		case OpParam, OpConv:
		case OpLoad, OpStore:
			if !slices.ContainsFunc(f.Locals, func(l Global) bool { return l.Name == i.Name && !l.Volatile }) {
				conversion, wide = false, false
			}
		case OpConst, OpAdd, OpSub, OpMul, OpDiv, OpMod, OpAnd, OpOr, OpXor, OpShl, OpShr, OpEq, OpNe, OpLt, OpLe, OpGt, OpGe:
			conversion = false
		default:
			conversion, wide = false, false
			if i.Op == OpALoad && slices.Contains(call.Bases[:], i.Name) {
				reader = true
			}
		}
	}
	return (f.Internal && len(f.Params) > 0) || f.Inline || reader || conversion || wide
}

// Only forward complete, same-typed private cells within a basic block.
// A variable-index store invalidates every offset in that array. Passing
// an address to any remaining call excludes that object altogether.
func (e *evaluator) forwardLocals(q *Program, f *Func) {
	private := map[string]Type{}
	for _, l := range f.Locals {
		if o, ok := e.objects[l.Name]; ok && o.base == l.Name && !e.exposed[o.base] {
			private[l.Name] = l.Type
		}
	}
	for _, o := range f.Objects {
		if len(o.RecordTypes) > 0 {
			delete(private, o.Name)
		}
	}
	leaders := make([]bool, len(f.Code)+1)
	for pc, i := range f.Code {
		if i.Op == OpJmp || i.Op == OpJz {
			leaders[i.Target] = true
			leaders[pc+1] = true
		}
		if i.Op == OpAsm || i.Op == OpRet {
			leaders[pc+1] = true
		}
	}
	code := slices.Clone(f.Code)
	drop := make([]bool, len(code))
	cells := map[evalCell]int{}
	constants := map[int]uint64{}
	alias := map[int]int{}
	for pc, i := range code {
		if leaders[pc] {
			clear(cells)
		}
		i.Args = slices.Clone(i.Args)
		i.operands(func(id *int) {
			if x, ok := alias[*id]; ok {
				*id = x
			}
		})
		code[pc] = i
		if i.Op == OpConst && !i.DepthLimit {
			constants[i.Dst] = i.Value
		}
		if i.Op == OpConv && f.Temps[i.X] == f.Temps[i.Dst] {
			alias[i.Dst] = i.X
			drop[pc] = true
			continue
		}
		typ := private[i.Name]
		if typ == Void {
			continue
		}
		cell := evalCell{base: i.Name}
		if i.Op == OpAStore || i.Op == OpALoad {
			id := i.X
			if i.Op == OpAStore {
				id = i.Y
			}
			offset, ok := constants[id]
			if !ok || offset%uint64(typ.Width()) != 0 || offset >= uint64(e.objects[i.Name].size) {
				if i.Op == OpAStore {
					clear(cells)
				}
				continue
			}
			cell.offset = int(offset)
		}
		switch i.Op {
		case OpStore, OpAStore:
			if f.Temps[i.X] == typ {
				cells[cell] = i.X
			} else {
				clear(cells)
			}
		case OpLoad, OpALoad:
			if id, ok := cells[cell]; ok && f.Temps[i.Dst] == typ {
				alias[i.Dst] = id
				drop[pc] = true
			}
		}
	}
	if len(alias) == 0 {
		return
	}
	e.eliminatePlan(f.Name, code, nil, drop, len(f.Temps), nil)
	if g, ok := q.rebuild(f, code, nil, drop, f.Temps); ok {
		*f = g
	}
}
