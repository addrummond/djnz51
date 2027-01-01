package ir

import "slices"

type argument struct {
	value                uint64
	seen, variable, used bool
	index                int
}

// The offset within a specialized pointer base can be evaluated like an
// integer. Retain the ABI slot when binding so the base survives on calls.
func (p *Program) commonArguments(offsets bool) map[string][]argument {
	params := map[string][]argument{}
	for _, f := range p.Funcs {
		params[f.Name] = make([]argument, len(f.Params))
	}
	for _, f := range p.Funcs {
		literals := map[int]uint64{}
		for _, i := range f.Code {
			switch i.Op {
			case OpParam:
				params[f.Name][i.Value].used = true
			case OpConst:
				literals[i.Dst] = i.Value
			case OpCall:
				for j, id := range i.Args {
					arg := &params[i.Name][j]
					value, ok := literals[id]
					if (!offsets && i.baseAt(j) != "") || !ok || arg.seen && value != arg.value {
						arg.variable = true
					}
					arg.seen, arg.value = true, value
				}
			}
		}
	}
	return params
}

// BindArguments removes unread parameters and parameters with a common
// literal. Preserve evaluation of every actual argument and all source PCs.
func (p *Program) BindArguments() *Program {
	params := p.commonArguments(false)
	changed := map[string]bool{}
	for name, args := range params {
		next := 0
		for j, arg := range args {
			if arg.seen && (!arg.variable || !arg.used) {
				args[j].index = -1
				changed[name] = true
			} else {
				args[j].index = next
				next++
			}
		}
	}
	if len(changed) == 0 {
		return p
	}
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	for k := range q.Funcs {
		f := &q.Funcs[k]
		args := params[f.Name]
		if changed[f.Name] {
			f.Arguments = slices.Clone(f.Arguments)
			for i, a := range f.Arguments {
				if a.Slot < 0 {
					continue
				}
				arg := args[a.Slot]
				a.Slot = arg.index
				if arg.index < 0 && !arg.variable {
					a.Constant = true
					a.Value = arg.value
				}
				f.Arguments[i] = a
			}
			f.Params = nil
			for j, t := range p.Funcs[k].Params {
				if args[j].index >= 0 {
					f.Params = append(f.Params, t)
				}
			}
		}
		// Share the original body until a parameter or call actually changes.
		copied := false
		for pc, i := range f.Code {
			switch i.Op {
			case OpParam:
				arg := args[i.Value]
				if arg.index == int(i.Value) {
					continue
				}
				if arg.index < 0 {
					i.Op = OpConst
					i.Value = arg.value
				} else {
					i.Value = uint64(arg.index)
				}
			case OpCall:
				if !changed[i.Name] {
					continue
				}
				old, bases := i.Args, i.Bases
				i.Args = nil
				i.Bases = nil
				if len(bases) > 0 {
					i.Bases = make([]string, len(old))
				}
				for j, id := range old {
					if index := params[i.Name][j].index; index >= 0 {
						i.Args = append(i.Args, id)
						if j < len(bases) {
							i.Bases[index] = bases[j]
						}
					}
				}
			default:
				continue
			}
			if !copied {
				f.Code = slices.Clone(f.Code)
				copied = true
			}
			f.Code[pc] = i
		}
	}
	return &q
}

// KnownOffsets reports byte offsets proved at every reachable call to
// each base-specialized parameter. Compute these on the current inputs
// so a cached image never supplies literal contents or a guessed offset.
func (p *Program) KnownOffsets() map[string]map[int]uint64 {
	result := map[string]map[int]uint64{}
	e := newEvaluator(p)
	args := map[string][]knownBits{}
	for _, j := range p.callerOrder() {
		f := &p.Funcs[j]
		a := args[f.Name]
		if len(a) == len(f.Params) && f.Recursion == nil {
			for k, param := range f.Arguments {
				i := param.Slot
				if param.Base != "" && i >= 0 && a[i].exact(f.Params[i]) {
					if result[f.Name] == nil {
						result[f.Name] = map[int]uint64{}
					}
					result[f.Name][k] = a[i].one
				}
			}
		}
		values, live := e.flow(f, a, nil)
		if e.steps < 0 {
			break
		}
		joinCallArgs(args, f, values, live, true)
	}
	return result
}
