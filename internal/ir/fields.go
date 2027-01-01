package ir

import "slices"

// FoldFields resolves pointers to global struct members when every caller
// supplies the same address. A member is constant only if every write in
// the linked program preserves its startup value, including writes in
// interrupt handlers and other threads.
func (p *Program) FoldFields() (*Program, error) {
	if p.hasCycles || len(p.Objects) == 0 {
		return p, nil
	}
	e, fields, fixed := p.structFields()
	if len(fields) == 0 {
		return p, nil
	}
	private := p.PrivateScalars()
	args := map[string][]evalValue{}
	// Resolve accesses first. An unclassified store anywhere can invalidate
	// a read even in a caller visited earlier, so defer all constant loads.
	edits := make([][]Inst, len(p.Funcs))
	for _, j := range p.callerOrder() {
		f := &p.Funcs[j]
		vals := e.fieldValues(f, private, args)
		for pc, i := range f.Code {
			if i.IntToPtr || i.Op == OpAsm && i.Assembly().UsesIndirectMemory() {
				return p, nil
			}
			switch i.Op {
			case OpAsm:
				delete(fixed, i.Name)
			case OpIndLoad, OpIndStore:
				addr, t := vals[i.X], f.Temps[i.X]
				if i.Op == OpIndStore {
					addr = vals[i.Y]
				} else {
					t = f.Temps[i.Dst]
				}
				g := fields[evalCell{addr.base, int(addr.bits)}]
				if g.Name == "" || g.Type != t || i.Volatile || i.Atomic != nil || i.VAArg {
					if i.Op == OpIndStore {
						fixed = nil
					}
					continue
				}

				if edits[j] == nil {
					edits[j] = slices.Clone(f.Code)
				}
				i.Name = g.Name
				if i.Op == OpIndLoad {
					i.Op, i.X = OpLoad, 0
				} else {
					i.Op, i.Y = OpStore, 0
				}
				edits[j][pc] = i
			}
			if i.Op == OpStore && (vals[i.X] != number(fixed[i.Name]) || i.Volatile || i.Atomic != nil) {
				delete(fixed, i.Name)
			}
		}
	}
	q := *p
	q.Funcs = slices.Clone(p.Funcs)
	changed := false
	for j := range q.Funcs {
		f := &q.Funcs[j]
		for pc, i := range f.Code {
			if edits[j] != nil {
				i = edits[j][pc]
			}
			if v, ok := fixed[i.Name]; ok && i.Op == OpLoad && !i.Volatile && i.Atomic == nil {
				if edits[j] == nil {
					edits[j] = slices.Clone(f.Code)
				}
				i.Op, i.Name, i.Value = OpConst, "", v
				edits[j][pc] = i
			}
		}
		if edits[j] != nil {
			changed = true
			f.Code = edits[j]
			mapping := f.replaceValues(nil, func(n string) bool { return private[n] == f.Name })
			if f.Name == "main" {
				q.mapMain(mapping)
			}
		}
	}
	if !changed {
		return p, nil
	}
	if err := q.Verify(); err != nil {
		return nil, err
	}
	return q.PropagateBits()
}

// Only ordinary structs have a unique scalar at each field offset.
// Thread copies and relocated initializers acquire values outside the IR.
func (p *Program) structFields() (*evaluator, map[evalCell]Global, map[string]uint64) {
	globals := map[string]Global{}
	for _, g := range p.Globals {
		globals[g.Name] = g
	}
	e := &evaluator{pointerType: p.pointerType(), objects: map[string]evalObject{}, sizes: map[string]int{}}
	fields := map[evalCell]Global{}
	fixed := map[string]uint64{}
	excluded := map[string]bool{}
	for _, rename := range p.tls {
		for _, dst := range rename {
			excluded[dst] = true
		}
	}
	for _, a := range p.Addresses {
		excluded[a.Destination] = true
	}
	for _, o := range p.Objects {
		if o.Array || o.Union || excluded[o.Name] || p.XDataLayout[o.Name].Fixed {
			continue
		}
		data := p.Initial[o.Name]
		off := 0
		for _, n := range o.Members {
			g := globals[n]
			width := g.Type.Width()
			fields[evalCell{o.Name, off}] = g
			e.objects[n] = evalObject{o.Name, off, o.Size}
			if !g.Volatile || p.ImplicitVolatile[n] {
				if len(data) == 0 {
					fixed[n] = 0
				} else if off+width <= len(data) {
					fixed[n] = tableValue(data, off, width)
				}
			}
			off += width
		}
		if off != o.Size {
			return nil, nil, nil
		}
		e.sizes[o.Name] = o.Size
	}

	return e, fields, fixed
}

// Keep an address symbolic through constant offsets, private spills and
// call chains. All reaching definitions and all callers must agree.
func (e *evaluator) fieldValues(f *Func, private map[string]string, args map[string][]evalValue) []evalValue {
	vals := make([]evalValue, len(f.Temps))
	stores := f.ScalarStores()
	for pc, i := range f.Code {
		if i.IntToPtr {
			continue
		}
		switch i.Op {
		case OpConst:
			vals[i.Dst] = number(i.Value)
		case OpAddr, OpConv:
			vals[i.Dst] = e.expression(f, i, vals[i.X], evalValue{}, nil)
		case OpAdd, OpSub:
			vals[i.Dst] = e.expression(f, i, vals[i.X], vals[i.Y], nil)
		case OpParam:
			if a := args[f.Name]; a != nil && f.Recursion == nil {
				vals[i.Dst] = a[i.Value]
			}
		case OpCall:
			a, seen := args[i.Name]
			if !seen {
				a = make([]evalValue, len(i.Args))
				args[i.Name] = a
			}
			for k, id := range i.Args {
				v := vals[id]
				if i.baseAt(k) != "" || seen && a[k] != v {
					v = evalValue{}
				}
				a[k] = v
			}
		case OpLoad:
			if private[i.Name] == f.Name {
				var v evalValue
				first := true
				if stores.Reaching(pc, func(def int) {
					next := vals[f.Code[def].X]
					if first {
						v = next
						first = false
					} else if v != next {
						v = evalValue{}
					}
				}) {
					vals[i.Dst] = v
				}
			}

		}
	}
	return vals
}
