package ir

import (
	"fmt"
	"maps"
	"slices"

	"github.com/addrummond/djnz51/internal/parse"
)

// A variable extent has a fixed reservation and a saved runtime size.
// Extents on a declaration are in bytes, outermost first, ending with
// the element size. A constant extent needs no frame slot.
type extent struct {
	limit int
	slot  string
	count string // Saved dimension, independent of the byte stride.
}

func (p *lowerer) extentValue(e extent, at token) int {
	if e.slot == "" {
		return p.value(Uint, Inst{Op: OpConst, Value: uint64(e.limit), Line: at.Line})
	}
	return p.value(Uint, Inst{Op: OpLoad, Name: e.slot, Line: at.Line})
}

// Subtract one in the unsigned counterpart of the promoted type. A
// negative, zero or oversized dimension fails before any narrowing.
func (p *lowerer) saveExtent(x int, dst extent, at token) {
	t := max(Int, p.fn.Temps[x])
	if t.Signed() {
		t++
	}
	x = p.convert(x, t, at)
	name, limit := dst.slot, dst.limit
	p.fn.Locals = append(p.fn.Locals, Global{Name: name, Type: Uint})
	p.emit(Inst{Op: OpStore, Name: name, X: p.convert(x, Uint, at), Line: at.Line})
	one := p.value(t, Inst{Op: OpConst, Value: 1, Line: at.Line})
	last := p.value(t, Inst{Op: OpSub, X: x, Y: one, Line: at.Line})
	cap := p.value(t, Inst{Op: OpConst, Value: uint64(limit), Line: at.Line})
	bad := p.value(Int, Inst{Op: OpGe, X: last, Y: cap, Line: at.Line})
	ok := p.emit(Inst{Op: OpJz, X: bad, Line: at.Line})
	p.trap(at.Line, "invalid variable-length array bound")
	p.patch(ok)
}

type arrayPlan struct {
	at            token
	bounds        []arrayBound
	dims          []int
	counts, sizes []extent
}

func (p *frontend) automaticArrayLimit(bounds []arrayBound) int {
	if slices.ContainsFunc(bounds, func(b arrayBound) bool { return b.value != nil }) {
		return max(256, p.model.XDATABytes)
	}
	return maxObjectSize
}

// Allocate symbolic extent names before checking uses such as sizeof a.
// Dynamic dimensions are evaluated in declaration order, then the products
// are formed from the innermost row outwards.
func (p *frontend) planShape(bounds []arrayBound, element, limit int, at token, base string) *arrayPlan {
	if element > limit {
		p.fail(at, "array size exceeds %d bytes", limit)
		return nil
	}
	a := &arrayPlan{at: at, bounds: bounds, sizes: make([]extent, len(bounds)+1)}
	for k, b := range bounds {
		n := extent{limit: b.fixed}
		if b.value != nil {
			n = extent{limit: limit / element, slot: fmt.Sprintf("%s.count.%d", base, k)}
		} else if b.fixed <= 0 || b.fixed > limit {
			p.fail(b.at, "expected array size in 1..%d", limit)
			return nil
		}
		a.dims = append(a.dims, n.limit)
		a.counts = append(a.counts, n)
	}
	a.sizes[len(bounds)] = extent{limit: element}
	for k := len(bounds) - 1; k >= 0; k-- {
		n, row := a.counts[k], a.sizes[k+1]
		switch {
		case n.slot == "" && row.slot == "":
			if n.limit > limit/row.limit {
				p.fail(at, "array size exceeds %d bytes", limit)
				return nil
			}
			a.sizes[k] = extent{limit: n.limit * row.limit}
		case row.slot == "" && row.limit == 1:
			a.sizes[k] = n
		case n.slot == "" && n.limit == 1:
			a.sizes[k] = row
		default:
			size := limit
			if n.limit <= limit/row.limit {
				size = n.limit * row.limit
			}
			a.sizes[k] = extent{limit: size, slot: fmt.Sprintf("%s.size.%d", base, k)}
		}
	}
	for k, n := range a.counts {
		a.sizes[k].count = n.slot
	}
	return a
}

func (p *frontend) captureShape(bounds []arrayBound, element, limit int, at token) ([]int, []extent) {
	a := p.planShape(bounds, element, limit, at, p.localName("vla"))
	if a == nil {
		return nil, nil
	}
	if a.sizes[0].slot != "" {
		p.planEffects([]typeEffect{{shape: a}})
	}
	return a.dims, a.sizes
}

func (p *lowerer) lowerExtents(a *arrayPlan) {
	for k, b := range a.bounds {
		if b.value == nil {
			continue
		}
		n := a.counts[k]
		v := p.lowerExpression(b.value)
		if p.failed {
			return
		}
		p.saveExtent(v, n, b.at)
	}
	for k := len(a.bounds) - 1; k >= 0; k-- {
		n, row, dst := a.counts[k], a.sizes[k+1], a.sizes[k]
		if dst.slot == "" || dst.slot == row.slot || dst.slot == n.slot {
			continue
		}
		t := Uint
		if n.limit > (maxObjectSize+1)/row.limit {
			t = Ulong
		}
		left := p.convert(p.extentValue(n, a.at), t, a.at)
		right := p.convert(p.extentValue(row, a.at), t, a.at)
		x := p.value(t, Inst{Op: OpMul, X: left, Y: right, Line: a.at.Line})
		p.saveExtent(x, dst, a.at)
	}
}

// Capture a varying dimension once, at the object or typedef declaration.
func (p *frontend) localArray(d *declaration, ops []dimension, init *parse.Initializer, typedef bool) {
	if ops[0].missing() || d.elementSize() == 0 || d.hasFlexibleMember() {
		d.length = p.arrayBound(d, false, ops, init, "")
		return
	}
	var bounds []arrayBound
	for _, op := range ops {
		if len(bounds) >= 64 {
			p.fail(d.pos, "too many array dimensions")
			return
		}
		if op.missing() || op.op != nil && (op.op.Star || op.op.Static || len(op.op.Qualifiers) > 0) {
			p.fail(op.at, "expected integer array bound")
			return
		}
		bounds = append(bounds, p.resolveBound(op))
		if p.failed {
			return
		}
	}
	dims, sizes := p.captureShape(bounds, d.elementSize(), p.automaticArrayLimit(bounds), d.pos)
	if p.failed {
		return
	}
	d.length = sizes[0].limit / d.elementSize()
	if len(dims) > 1 || typedef {
		d.dims = dims
	}
	if sizes[0].slot != "" {
		if init != nil {
			p.fail(d.pos, "variable-length array cannot have an initializer")
			return
		}
		d.extents = sizes
		if typedef {
			d.name = d.pos.Text
			return
		}
		if p.reservations == nil {
			p.reservations = map[string]reservation{}
		}
		p.reservations[d.name] = reservation{sizes[0].slot, d.elementSize()}
	}
}

func (p *frontend) activeArrays() []string {
	var active []string
	for _, scope := range p.scopes {
		for _, d := range scope {
			if d.ctype.variablyModified() {
				active = append(active, d.name)
			}
		}
	}
	return active
}

func entersArrayScope(from, to []string) bool {
	for _, name := range to {
		if !slices.Contains(from, name) {
			return true
		}
	}
	return false
}

// Array parameters pass a pointer. Only the trailing dimensions affect
// indexing, but the outer expression may have side effects at entry.
type arrayParameter struct {
	plan       *arrayPlan
	nested     *declaration // Pointer elements retain their own target type.
	rank       int
	fixed      []int
	bounds     []arrayBound
	star       bool
	incomplete bool
}

func (p *frontend) arrayParameter(fn *declaration, k int, ops []dimension) {
	a := arrayParameter{}
	for _, op := range ops {
		at := op.at
		if a.rank == 64 {
			p.fail(at, "too many array dimensions")
			return
		}
		a.rank++
		a.fixed = append(a.fixed, 0)
		if op.missing() {
			star := op.op != nil && op.op.Star
			// A synthetic first dimension denotes an explicit pointer.
			// Its target may be an array of unknown outer bound.
			unknown := a.rank == 2 && ops[0].op == nil && ops[0].saved == nil && !star
			a.incomplete = a.incomplete || unknown
			if op.op != nil && op.op.Static || a.rank != 1 && !star && !unknown {
				p.fail(at, "expected integer array bound")
				return
			}
			a.star = a.star || star
			a.bounds = append(a.bounds, arrayBound{at: at, fixed: 1})
		} else {
			b := p.resolveBound(op)
			if p.failed {
				return
			}
			a.fixed[a.rank-1] = b.fixed
			a.bounds = append(a.bounds, b)
		}
	}
	if fn.arrays == nil {
		fn.arrays = map[int]arrayParameter{}
	}
	fn.arrays[k] = a
}

func (p *frontend) parameterShapes() {
	for j := range p.signature.params {
		k := j
		if p.signature.parameterInfo != nil && j < len(p.signature.declarationOrder) {
			k = p.signature.declarationOrder[j]
		}
		a, ok := p.signature.arrays[k]
		if !ok {
			continue
		}
		if a.star {
			p.fail(a.bounds[0].at, "[*] requires prototype scope")
			return
		}
		if outer := a.bounds[0].value; outer != nil {
			p.planEffects([]typeEffect{{operand: outer}})
		}
		if p.failed {
			return
		}
		if a.plan != nil && a.plan.sizes[0].slot != "" {
			p.planEffects([]typeEffect{{shape: a.plan}})
		}
		if a.nested != nil {
			p.planEffects(a.nested.effects)
		}
	}
}

// Allocate symbolic row sizes while checking the signature. A later
// parameter can use sizeof on this row. Only a definition evaluates the
// bounds, in parameter order on entry.
func (p *frontend) parameterRow(a *arrayParameter, arg *formalType) {
	bounds := a.bounds[1:]
	if a.incomplete {
		bounds = bounds[1:]
	}
	width := arg.pointee.Width()
	if arg.record.tag != "" {
		width = arg.record.layout().elementSize()
	}
	name := ""
	if slices.ContainsFunc(bounds, func(b arrayBound) bool { return b.value != nil }) {
		name = p.localName("vla")
	}
	a.plan = p.planShape(bounds, width, p.automaticArrayLimit(bounds), a.bounds[0].at, name)
	if a.plan == nil {
		return
	}
	row := declaration{typ: arg.pointee}
	if a.nested != nil {
		row = *a.nested
		row.effects = nil
	}
	row.dims, row.extents = a.plan.dims, a.plan.sizes
	if a.incomplete {
		row.prependUnknownBound()
	}
	row.dims = append([]int{1}, row.dims...)
	row.extents = append([]extent{{}}, row.extents...)
	arg.row = &row
}

type reservation struct {
	slot string
	unit int
}

// Use the same control-flow proofs as partial evaluation. A bound may
// come from a local assignment in another block or vary around a loop.
// Round down to a whole number of elements. The size is always a multiple
// of the element width on paths that pass the runtime guard.
func (p *lowerer) sizeReservations() {
	if len(p.reservations) == 0 {
		return
	}
	f := p.fn
	e := newEvaluator(&Program{Funcs: []Func{*f}})
	values, live := e.flow(f, make([]knownBits, len(f.Params)), nil)
	if live == nil {
		return
	}
	// Numeric bounds retain information lost in a bit mask, for
	// example the upper bound of (x & 7) + 1 is eight, not fifteen.
	// Start with unknown loads. Each pass can tighten another local
	// dependency and is independently safe if we stop before convergence.
	var limits map[string]Bound
	for range 5 {
		v := f.UnsignedBounds(func(i Inst) (Bound, bool) {
			o, ok := e.objects[i.Name]
			b, known := limits[i.Name]
			return b, i.Op == OpLoad && ok && o.base == i.Name && !e.exposed[o.base] && known
		})
		next := map[string]Bound{}
		for pc, i := range f.Code {
			if live[pc] && i.Op == OpStore {
				b := min(v[i.X], Bound(f.Temps[i.X].mask()&^values[i.X].zero))
				next[i.Name] = max(next[i.Name], b)
			}
		}
		if maps.Equal(limits, next) {
			break
		}
		limits = next
	}
	for k, o := range f.Objects {
		if r, ok := p.reservations[o.Name]; ok {
			size := int(limits[r.slot]) / r.unit * r.unit
			if size > 0 && size < o.Size {
				f.Objects[k].Size = size
			}
		}
	}
}
