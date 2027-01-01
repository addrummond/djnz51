package ir

import (
	"maps"
	"slices"
	"strconv"
)

// A state and all its copies need one encoding. Include comparison-only
// values so an unreachable case cannot collide with a reachable one.
type stateSlot struct {
	typ                      Type
	object                   string
	links                    []string
	values                   []uint64
	invalid, tested, written bool
}

func (p *Program) stateSlots() map[string]*stateSlot {
	slots := map[string]*stateSlot{}
	add := func(g Global) {
		if !g.Volatile && (g.Type == Int || g.Type == Uint) && !p.ImplicitVolatile[g.Name] {
			slots[g.Name] = &stateSlot{typ: g.Type, object: g.Name}
		}
	}
	for _, g := range p.Globals {
		add(g)
	}
	// A one-field record can shrink only if no use observes its layout.
	for _, o := range p.Objects {
		for _, n := range o.Members {
			if s := slots[n]; s != nil {
				if o.Array || o.Union || len(o.Members) != 1 || o.Size != 2 {
					delete(slots, n)
				} else {
					s.object = o.Name
				}
			}
		}
	}
	private := p.PrivateScalars()
	for _, f := range p.Funcs {
		for _, l := range f.Locals {
			if private[l.Name] == f.Name {
				add(l)
			}
		}
	}
	blocked := map[string]bool{}
	for _, a := range p.Addresses {
		blocked[a.Base] = true
		blocked[a.Destination] = true
	}
	for _, f := range p.Funcs {
		for _, i := range f.Code {
			if i.Op != OpLoad && i.Op != OpStore || i.Atomic != nil || i.Volatile {
				blocked[i.Name] = true
			}
			for _, base := range i.Bases {
				blocked[base] = true
			}
		}
	}
	for name, s := range slots {
		if blocked[name] || blocked[s.object] || p.RAMRegions[s.object] != "" || p.Bools[name] {
			delete(slots, name)
			continue
		}
		if data := p.Initial[s.object]; len(data) == 2 {
			s.values = append(s.values, uint64(data[0])|uint64(data[1])<<8)
		}
	}
	return slots
}

// Only equality, zero tests, literal writes and copies preserve meaning
// under an arbitrary injective renumbering with zero fixed.
func stateUses(f Func, slots map[string]*stateSlot) {
	defs := make([]int, len(f.Temps))
	uses := make([]int, len(f.Temps))
	for pc := range f.Code {
		i := &f.Code[pc]
		if i.definesTemp() {
			defs[i.Dst] = pc
		}
		i.operands(func(x *int) { uses[*x]++ })
	}
	record := func(s *stateSlot, id int) {
		lit := f.Code[defs[id]]
		if lit.Op != OpConst || lit.DepthLimit || lit.IntToPtr || uses[id] != 1 {
			s.invalid = true
			return
		}
		s.values = append(s.values, lit.Value)
	}
	for pc := range f.Code {
		i := &f.Code[pc]
		if s := slots[i.Name]; s != nil && i.Op == OpStore {
			src := f.Code[defs[i.X]]
			if src.Op == OpLoad && slots[src.Name] != nil {
				s.links = append(s.links, src.Name)
				slots[src.Name].links = append(slots[src.Name].links, i.Name)
			} else {
				record(s, i.X)
				s.written = true
			}
		}
		i.operands(func(x *int) {
			src := f.Code[defs[*x]]
			s := slots[src.Name]
			if src.Op != OpLoad || s == nil {
				return
			}
			switch i.Op {
			case OpStore:
				if slots[i.Name] == nil {
					s.invalid = true
				}
			case OpEq, OpNe:
				other := i.Y
				if *x == i.Y {
					other = i.X
				}
				record(s, other)
				s.tested = true
			case OpJz:
				s.tested = true
			default:
				s.invalid = true
			}
		})
	}
}

func stateCodes(slots map[string]*stateSlot) map[string][]int {
	codes := map[string][]int{}
	seen := map[string]bool{}
	for name := range slots {
		if seen[name] {
			continue
		}
		seen[name] = true
		group := []string{name}
		values := []uint64{0}
		var invalid, tested, written bool
		for j := 0; j < len(group); j++ {
			s := slots[group[j]]
			invalid = invalid || s.invalid
			tested = tested || s.tested
			written = written || s.written
			values = append(values, s.values...)
			for _, n := range s.links {
				if !seen[n] {
					seen[n] = true
					group = append(group, n)
				}
			}
		}
		if invalid || !tested || !written {
			continue
		}
		slices.Sort(values)
		values = slices.Compact(values)
		if len(values) < 2 || len(values) > 256 {
			continue
		}
		original := make([]int, len(values))
		for k, v := range values {
			original[k] = int(v)
			if slots[name].typ.Signed() {
				original[k] = int(int16(v))
			}
		}
		for _, n := range group {
			codes[n] = original
		}
	}
	return codes
}

func stateCode(values []int, v uint64) uint64 {
	for j, x := range values {
		if uint16(x) == uint16(v) {
			return uint64(j)
		}
	}
	panic("missing state value")
}

func (p *Program) compactStates() *Program {
	slots := p.stateSlots()
	for _, f := range p.Funcs {
		stateUses(f, slots)
	}
	codes := stateCodes(slots)
	if len(codes) == 0 {
		return p
	}
	q := *p
	q.StateValues = maps.Clone(codes)
	q.Initial = maps.Clone(p.Initial)
	q.Objects = slices.Clone(p.Objects)
	for j, o := range q.Objects {
		if len(o.Members) == 1 && codes[o.Members[0]] != nil {
			q.Objects[j].Size = 1
			q.StateValues[o.Name] = codes[o.Members[0]]
		}
	}
	narrow := func(gs []Global) []Global {
		out := slices.Clone(gs)
		for j, g := range out {
			if codes[g.Name] != nil {
				out[j].Type = Byte
			}
		}
		return out
	}
	q.Globals = narrow(p.Globals)
	for n, data := range q.Initial {
		if vals := q.StateValues[n]; vals != nil {
			q.Initial[n] = []byte{byte(stateCode(vals, uint64(data[0])|uint64(data[1])<<8))}
		}
	}
	q.Funcs = slices.Clone(p.Funcs)
	for j, f := range p.Funcs {
		f.Locals = narrow(f.Locals)
		f.Temps = slices.Clone(f.Temps)
		code := slices.Clone(f.Code)
		def := make([]int, len(f.Temps))
		extra := map[int][]Inst{}
		for pc, i := range code {
			if i.definesTemp() {
				def[i.Dst] = pc
			}
			switch i.Op {
			case OpLoad:
				if codes[i.Name] != nil {
					f.Temps[i.Dst] = Byte
				}
			case OpStore:
				if vals := codes[i.Name]; vals != nil {
					v := &code[def[i.X]]
					if v.Op == OpConst {
						v.Value = stateCode(vals, v.Value)
						f.Temps[i.X] = Byte
						if p.Listing {
							note := stateNote("store", i.Line, v.Value, vals)
							v.Optimization = note
							code[pc].Optimization = note
						}
					}
				}
			case OpEq, OpNe:
				x, y := i.X, i.Y
				if code[def[x]].Op == OpConst {
					x, y = y, x
				}
				src := code[def[x]]
				if vals := codes[src.Name]; src.Op == OpLoad && vals != nil {
					lit := &code[def[y]]
					lit.Value = stateCode(vals, lit.Value)
					if p.Listing {
						note := stateNote("test", i.Line, lit.Value, vals)
						code[def[x]].Optimization = note
						lit.Optimization = note
						code[pc].Optimization = note
						if pc+1 < len(code) && code[pc+1].Op == OpJz && code[pc+1].X == i.Dst {
							code[pc+1].Optimization = note
						}
					}
					// Promote the byte for C integer comparisons.
					cv := Inst{Op: OpConv, X: x, Dst: len(f.Temps), Line: i.Line, Origin: i.Origin}
					f.Temps = append(f.Temps, f.Temps[y])
					extra[pc] = []Inst{cv}
					code[pc].X, code[pc].Y = cv.Dst, y
				}
			}
		}
		g, ok := q.rebuild(&f, code, extra, make([]bool, len(code)), f.Temps)
		if !ok {
			return p
		}
		q.Funcs[j] = g
	}
	return &q
}

// OptimizeDispatch tries a linked alternative after literal conversions
// have been folded to the target type.
func (p *Program) OptimizeDispatch() (*Program, error) {
	folded, pcs := p.FoldConstants()
	if pcs != nil {
		folded.mapMain(pcs)
	}
	q := folded.compactStates().narrowDispatch()
	if q == folded {
		return p, nil
	}
	return q, q.Verify()
}

func stateNote(kind string, line int, code uint64, values []int) *Optimization {
	return &Optimization{Kind: "state " + kind, Header: line, First: code, Values: []string{strconv.Itoa(values[code])}}
}
