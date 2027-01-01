package ir

import (
	"fmt"
	"maps"
	"slices"
)

// Keep source distinctions erased by the calling convention until the
// diagnostic pass. A zero type means we cannot check this access.
type accessType struct {
	scalar  Type
	pointer bool
	target  Type
}

type typedAccess struct {
	at        token
	typ       accessType
	emptyPack string // Symbolic identity of a zero-length argument block.
}

type typedObject struct {
	typ accessType
	at  token
	arg int // One-based argument number, zero for ordinary objects.
	end bool
}

func argumentType(t Type, source *sourceType) accessType {
	if source == nil {
		return accessType{}
	}
	a := accessType{scalar: t}
	if s := source.decay(); s.kind == cPointer {
		a.pointer = true
		if s.element.kind == cScalar {
			a.target = s.element.scalar
		}
	}
	return a
}

func (t accessType) String() string {
	if t.pointer {
		if t.target.IsByte() {
			return "char *"
		}
		if t.target == Void {
			return "pointer"
		}
		return accessType{scalar: t.target}.String() + " *"
	}
	switch t.scalar {
	case Float24:
		return "__float24"
	case Float:
		return "float"
	case Double:
		return "double"
	case LongDouble:
		return "long double"
	}
	return cType(t.scalar)
}

func (t accessType) accepts(u accessType) bool {
	if t.scalar == Void || u.scalar == Void {
		return true
	}
	if t.pointer != u.pointer {
		return false
	}
	if t.pointer {
		return t.target == Void || u.target == Void || t.target == u.target || t.target.IsByte() && u.target.IsByte()
	}
	// A signed/unsigned pair can be valid for a shared value.
	return t.scalar == u.scalar || !t.scalar.real() && !u.scalar.real() && t.scalar.Width() == u.scalar.Width()
}

func (p *Program) rememberType(name string, offset int, obj typedObject) {
	if p.accessTypes == nil {
		p.accessTypes = map[evalCell]typedObject{}
	}
	p.accessTypes[evalCell{name, offset}] = obj
}

type accessChecker struct {
	*evaluator
	types map[evalCell]typedObject
	warn  func(token, string)
}

func (p *Program) checkAccesses(warn func(token, string)) {
	needed := slices.ContainsFunc(p.Funcs, func(f Func) bool {
		return slices.ContainsFunc(f.Code, func(i Inst) bool { return i.access != nil })
	})
	if !needed {
		p.accessTypes = nil
		return
	}
	c := accessChecker{evaluator: newEvaluator(p), types: p.accessTypes, warn: warn}
	c.walk("main", nil, nil, 0)
	for _, name := range p.ThreadRoots {
		c.walk(name, nil, nil, 0)
	}
	for _, name := range p.Interrupts {
		c.walk(name, nil, nil, 0)
	}
	p.accessTypes = nil
	for _, f := range p.Funcs {
		for pc := range f.Code {
			f.Code[pc].access = nil
		}
	}
}

func (c *accessChecker) check(i Inst, addr evalValue) {
	if addr.base == "" || i.access == nil {
		return
	}
	obj, ok := c.types[evalCell{addr.base, int(addr.bits)}]
	if !ok {
		return
	}
	want := i.access.typ
	switch {
	case obj.end && want.scalar == Void:
		c.warn(obj.at, fmt.Sprintf("missing variadic argument %d", obj.arg))
	case obj.end:
		c.warn(obj.at, fmt.Sprintf("missing variadic argument %d (va_arg reads %s)", obj.arg, want))
	case want.accepts(obj.typ):
		return
	case obj.arg != 0:
		c.warn(obj.at, fmt.Sprintf("variadic argument %d has type %s, but va_arg reads %s", obj.arg, obj.typ, want))
	case !want.scalar.IsByte():
		c.warn(i.access.at, fmt.Sprintf("access to %s object through incompatible %s lvalue", obj.typ, want))
	}
}

// Follow a call with its own symbolic argument values before pointer
// specialization and floating-point lowering. Only private, unaliased
// scalar slots retain values across instructions.
func (c *accessChecker) walk(name string, args []evalValue, bases map[string]string, depth int) {
	f := c.funcs[name]
	if f == nil || depth > 24 || len(f.Temps) > 8192 || len(args) != len(f.Params) || c.steps <= 0 {
		return
	}
	vals := make([]evalValue, len(f.Temps))
	slots := map[string]evalValue{}
	loops := map[int]map[string]evalValue{}
	resolve := func(base string) string {
		if b, ok := bases[base]; ok {
			return b
		}
		return base
	}
	for pc := 0; pc < len(f.Code) && c.steps > 0; {
		c.steps--
		i := f.Code[pc]
		x, y := evalInputs(i, vals)
		var v evalValue
		switch i.Op {
		case OpJmp, OpJz:
			if next, ok := nextPC(i, pc, x); ok {
				// Temporaries are block-local and arguments are fixed for
				// this call. Repeating a loop header with the same slots
				// can only repeat the same checks. Keep one snapshot per
				// header and charge the comparison to the evaluation budget.
				if next <= pc {
					c.steps -= len(slots)
					if first, seen := loops[next]; !seen {
						loops[next] = maps.Clone(slots)
					} else if maps.Equal(first, slots) {
						return
					}
				}
				pc = next
				continue
			}
			if i.Trap() != "" || i.Target <= pc {
				return
			}
			pc = c.skipBranch(f, pc, slots)
			continue
		case OpRet, OpAsm:
			return
		case OpParam:
			v = args[i.Value]
		case OpStore:
			if o, ok := c.objects[i.Name]; ok && o.base == i.Name && !c.exposed[o.base] {
				slots[i.Name] = x
			}
		case OpLoad:
			v = slots[i.Name]
		case OpCall:
			actual := make([]evalValue, len(i.Args))
			var bindings map[string]string
			for k, id := range i.Args {
				actual[k] = vals[id]
				if base := i.baseAt(k); base != "" {
					if bindings == nil {
						bindings = map[string]string{}
					}
					bindings[formal(i.Name, k)] = resolve(base)
				}
			}
			c.walk(i.Name, actual, bindings, depth+1)
		case OpIndStore:
			c.check(i, y)
		case OpIndLoad:
			c.check(i, x)
			v = c.expression(f, i, x, y, nil)
		case OpAddr:
			i.Name = resolve(i.Name)
			v = c.expression(f, i, x, y, nil)
			// Mutable globals have no evaluator memory, but their
			// declared types are still known.
			if !v.known && x.known && x.base == "" {
				v = x
				v.base = i.Name
			}
		case OpALoad:
			i.Name = resolve(i.Name)
			i.Op = OpLookup
			v = c.expression(f, i, x, y, nil)
		default:
			if i.definesTemp() {
				switch {
				case i.Op == OpConst && i.access != nil:
					v = evalValue{known: true, base: i.access.emptyPack}
				case i.Op == OpConv && x.base != "" && !i.IntToPtr && f.Temps[i.Dst] == c.pointerType:
					v = x
				default:
					v = c.expression(f, i, x, y, nil)
				}
			}
		}
		if i.definesTemp() {
			vals[i.Dst] = v
		}
		pc++
	}
}

// Resume at the furthest forward exit of an unresolved branch. Visit
// reachable instructions only, so a jump over a disjoint case preserves
// slots that only that case writes. Loop back edges can add more stores.
func (c *accessChecker) skipBranch(f *Func, pc int, slots map[string]evalValue) int {
	end := f.Code[pc].Target
	seen := map[int]bool{}
	work := []int{pc + 1}
	for len(work) > 0 {
		j := work[len(work)-1]
		work = work[:len(work)-1]
	path:
		for j != end && !seen[j] {
			c.steps--
			if c.steps <= 0 || j >= len(f.Code) {
				return len(f.Code)
			}
			seen[j] = true
			i := f.Code[j]
			switch i.Op {
			case OpStore:
				delete(slots, i.Name)
			case OpAsm:
				return len(f.Code)
			case OpRet:
				break path
			case OpJmp, OpJz:
				if i.Target > end {
					work = append(work, end)
					end = i.Target
				}
				if i.Op == OpJmp {
					j = i.Target
					continue
				}
				work = append(work, i.Target)
			}
			j++
		}
	}
	return end
}
