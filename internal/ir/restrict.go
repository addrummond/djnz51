package ir

import "slices"

// ReuseRestrictedLoads runs before helper inlining. Each definition gets
// its own proof and only the replacement operands travel into a caller.
// No alias assumptions about different calls survive the transformation.
func (p *Program) ReuseRestrictedLoads() *Program {
	var owner map[string]string
	var observable map[string]bool
	var q *Program
	for j, f := range p.Funcs {
		if f.Recursion != nil || !slices.ContainsFunc(f.Arguments, func(a Argument) bool { return a.Restricted }) {
			continue
		}
		if owner == nil {
			owner = p.PrivateScalars()
			observable = p.volatileNames()
			for n := range p.Registers {
				observable[n] = true
			}
			// An unspecialized pointer may reach any escaped interrupt-shared object.
			observable[""] = len(p.ImplicitVolatile) != 0
		}
		private := func(n string) bool { return owner[n] == f.Name }
		aliases := f.restrictedLoads(private, observable)
		if len(aliases) == 0 {
			continue
		}
		if q == nil {
			next := *p
			next.Funcs = slices.Clone(p.Funcs)
			q = &next
		}
		f.replaceValues(aliases, private)
		q.Funcs[j] = f
	}
	if q == nil || q.Verify() != nil {
		return p
	}
	return q
}

// A positive root identifies a restricted parameter slot plus one.
// A scalar offset must be independent of all restricted parameters.
// Unknown expressions (including pointer differences) prove neither.
type addressOrigin struct {
	root int
	base string // Nonempty until an array-relative offset becomes an address.
}

func (f *Func) restrictedLoads(private func(string) bool, observable map[string]bool) map[int]int {
	scalar := addressOrigin{root: -1}
	params := make([]addressOrigin, len(f.Params))
	for _, a := range f.Arguments {
		if a.Slot < 0 {
			continue
		}
		params[a.Slot] = scalar
		if a.Restricted {
			params[a.Slot] = addressOrigin{a.Slot + 1, a.Base}
		}
	}
	starts := make([]bool, len(f.Code))
	writes := map[string]int{}
	for _, i := range f.Code {
		if i.Op == OpStore {
			writes[i.Name]++
		}
		if i.Op == OpJmp || i.Op == OpJz {
			starts[i.Target] = true
		}
	}
	numbers := make([]int, len(f.Temps))
	origins := make([]addressOrigin, len(numbers))
	for id := range numbers {
		numbers[id] = id
	}
	// A private slot initialized once in the entry block has the same
	// value number on every path. Only the identity survives a branch,
	// never a previously loaded value or a cross-block operand.
	entry := true
	fixed := map[string]int{}
	slots := map[string]int{}
	expressions := map[expressionKey]int{}
	loads := map[expressionKey]int{}
	aliases := map[int]int{}
	reset := func() {
		entry = false
		clear(slots)
		clear(expressions)
		clear(loads)
	}
	for pc, i := range f.Code {
		if starts[pc] {
			reset()
		}
		if i.Volatile || i.Atomic != nil {
			reset()
			continue
		}
		var key expressionKey
		var origin addressOrigin
		switch i.Op {
		case OpJmp, OpJz, OpRet, OpAsm, OpCall:
			reset()
		case OpStore:
			if private(i.Name) {
				if entry && writes[i.Name] == 1 {
					fixed[i.Name] = numbers[i.X]
				} else {
					slots[i.Name] = numbers[i.X]
				}
			} else {
				clear(loads)
			}
		case OpLoad:
			if id, ok := fixed[i.Name]; ok {
				numbers[i.Dst] = id
			} else if id, ok := slots[i.Name]; ok {
				numbers[i.Dst] = id
			}
		case OpConst, OpParam:
			key = expressionKey{op: i.Op, value: i.Value}
			origin = scalar
			if i.Op == OpParam {
				origin = params[i.Value]
			}
		case OpConv, OpAddr:
			if i.IntToPtr {
				continue
			}
			x := numbers[i.X]
			origin = origins[x]
			if i.Op == OpAddr {
				if origin.root <= 0 || origin.base != i.Name || observable[i.Name] {
					continue
				}
				origin.base = ""
			}
			key = expressionKey{op: i.Op, x: x, name: i.Name, wide: i.WideIndex}
		case OpAdd, OpSub, OpMul, OpShl, OpShr, OpAnd, OpOr, OpXor:
			x, y := numbers[i.X], numbers[i.Y]
			if origins[y] != scalar {
				continue
			}
			if origins[x] != scalar && i.Op != OpAdd && i.Op != OpSub {
				continue
			}
			origin = origins[x]
			key = expressionKey{op: i.Op, x: x, y: y}
		case OpAStore, OpIndStore:
			addr := origins[numbers[i.Y]]
			if addr.root <= 0 || addr.base != i.Name || observable[i.Name] {
				clear(loads)
				continue
			}
			// C11 6.7.3.1 applies to accesses to a modified object.
			// Distinct offsets from the same root may still overlap.
			for k := range loads {
				if origins[k.x].root == addr.root {
					delete(loads, k)
				}
			}
		case OpALoad, OpIndLoad:
			x := numbers[i.X]
			addr := origins[x]
			if addr.root <= 0 || addr.base != i.Name || observable[i.Name] {
				continue
			}
			k := expressionKey{op: i.Op, x: x, name: i.Name, typ: f.Temps[i.Dst], wide: i.WideIndex}
			if id, ok := loads[k]; ok {
				aliases[i.Dst] = id
			} else {
				loads[k] = i.Dst
			}
		}
		if key.op != OpInvalid {
			key.typ = f.Temps[i.Dst]
			if id, ok := expressions[key]; ok {
				numbers[i.Dst] = id
			} else {
				expressions[key] = i.Dst
				origins[i.Dst] = origin
			}
		}
	}
	return aliases
}
