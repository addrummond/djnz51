package ir

import "slices"

// A defined load or store spanning the entire backing object must start
// at byte zero. Use linked storage sizes, including specialized call
// bases. A parameter's declared array bound says nothing about its caller.
// OpAddr can legally form a one-past pointer and keeps its original offset.
func (q *Program) foldFullWidthOffsets() bool {
	sizes := map[string]int{}
	add := func(objects []Object) {
		for _, o := range objects {
			if o.Array && len(o.RecordTypes) == 0 {
				sizes[o.Name] = o.Size
			}
		}
	}
	add(q.Objects)
	for j := range q.Funcs {
		f := &q.Funcs[j]
		// WithDepth can grow an automatic recursion save array from one
		// slot to a full page after this pass. Its initial size is provisional.
		if f.DepthCapacity() == 0 {
			add(f.Objects)
		}
	}
	for _, t := range q.Tables {
		sizes[t.Name] = len(t.Data)
	}
	if len(sizes) == 0 {
		return false
	}
	var volatile map[string]bool
	changed := false
	for j := range q.Funcs {
		f := &q.Funcs[j]
		var zeros constantInsertions
		literal := make([]bool, len(f.Temps))
		for pc, i := range f.Code {
			index, value := i.X, i.Dst
			switch i.Op {
			case OpConst:
				literal[i.Dst] = true
				continue
			case OpALoad, OpLookup:
			case OpAStore:
				index, value = i.Y, i.X
			default:
				continue
			}
			if literal[index] || sizes[i.Name] != f.Temps[value].Width() || i.Atomic != nil {
				continue
			}
			if len(zeros) == 0 {
				f.Code = slices.Clone(f.Code)
				f.Temps = slices.Clip(f.Temps)
			}
			zero := zeros.before(f, pc, Int, 0)
			if i.Op == OpAStore {
				f.Code[pc].Y = zero
			} else {
				f.Code[pc].X = zero
			}
			f.Code[pc].WideIndex = false
		}
		if len(zeros) == 0 {
			continue
		}
		if volatile == nil {
			volatile = q.volatileNames()
		}
		// Replace only the offset operand. Its computation can also feed a
		// store or a call, and a volatile read remains observable even if unused.
		mapping := zeros.apply(f)
		kept := f.replaceValues(nil, func(name string) bool { return !volatile[name] })
		if f.Name == "main" {
			q.mapMain(mapping)
			q.mapMain(kept)
		}
		changed = true
	}
	return changed
}
