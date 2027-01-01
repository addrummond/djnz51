package mcs51

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// Each aggregate is one lifetime, including all of its fields and union
// views. An address visible outside the direct access sequence reserves
// storage throughout the activation, including any calls it makes.
type lifetime struct {
	owner    string
	touches  []int
	exposed  bool
	live     []bool
	prepared bool
	level    int
	blocked  map[string]bool
}

func (v *lifetime) at(pc int) bool { return v.exposed || v.live[pc] }

// Reserve the paths between accesses and subsequent reads, including
// loop back edges. Only a write of the same field, offset and width can
// end a known read's lifetime. Unknown indices may alias any element.
func (p *overlayPlanner) liveObjects(f ir.Func, objects map[string]*lifetime) {
	if len(objects) == 0 {
		return
	}
	n := len(f.Code)
	var indexed map[int]int
	var stored bool
	constants := map[int]uint64{}
	pointers := map[int]*lifetime{}
	// Most PCs have just one predecessor. Only joins need more storage.
	prev := make([][]int, n)
	edges := make([]int, n)
	for pc := range prev {
		prev[pc] = edges[pc : pc : pc+1]
	}
	for pc, i := range f.Code {
		if i.Op == ir.OpConst {
			constants[i.Dst] = i.Value
		}
		if i.Op == ir.OpJmp || i.Op == ir.OpJz {
			prev[i.Target] = append(prev[i.Target], pc)
		}
		if i.Op != ir.OpJmp && i.Op != ir.OpRet && pc+1 < n {
			prev[pc+1] = append(prev[pc+1], pc)
		}
		// Accessing a nested array member can form a transient address.
		// Follow it through offset calculations to its dereference. IR
		// temporaries have one definition and cannot cross a block edge.
		// Any other use (including storing the pointer) may expose it.
		operands(i, func(id int) {
			v := pointers[id]
			if v == nil {
				return
			}
			switch {
			case (i.Op == ir.OpAdd || i.Op == ir.OpSub) && (pointers[i.X] == nil || pointers[i.Y] == nil):
				pointers[i.Dst] = v
			case i.Op == ir.OpCall:
				for k, arg := range i.Args {
					if arg == id && p.captures.retains(i.Name, k) {
						v.exposed = true
					}
				}
				v.touches = append(v.touches, pc)
			case i.Op == ir.OpIndLoad || i.Op == ir.OpIndStore && id == i.Y && i.X != i.Y:
				v.touches = append(v.touches, pc)
			default:
				v.exposed = true
			}
		})
		for _, base := range i.Bases {
			if v := objects[base]; v != nil {
				v.touches = append(v.touches, pc)
			}
		}
		if v := objects[i.Name]; v != nil {
			switch i.Op {
			case ir.OpAddr:
				pointers[i.Dst] = v
			case ir.OpALoad, ir.OpAStore, ir.OpLoad, ir.OpStore:
				// IndexedStores can only match a preceding indexed store.
				// Scalar-only overlays need no whole-program write analysis.
				if i.Op == ir.OpAStore {
					stored = true
				}
				if i.Op == ir.OpALoad && stored && indexed == nil {
					if p.values == nil {
						p.values = p.original.MemoryValues()
					}
					indexed = p.values.IndexedStores(f)
				}
				v.touches = append(v.touches, pc)
			default:
				v.exposed = true
			}
		}
	}
	type cell struct {
		name   string
		offset uint64
		size   int
	}
	// Use one bit per exact cell, with a catch-all bit for dynamic
	// accesses and excess cells. A store never kills the catch-all.
	const unknown uint64 = 1 << 63
	masks := make([]uint64, n)
	needed := make([]uint64, n)
	for _, v := range objects {
		if v.exposed || v.live != nil {
			continue
		}
		cells := map[cell]uint64{}
		mask := func(i ir.Inst) uint64 {
			k := cell{name: i.Name}
			if i.Op == ir.OpALoad || i.Op == ir.OpAStore {
				index, value := i.X, i.Dst
				if i.Op == ir.OpAStore {
					index, value = i.Y, i.X
				}
				at, ok := constants[index]
				if !ok {
					return unknown
				}
				k.offset, k.size = at, width(f.Temps[value])
			}
			if bit := cells[k]; bit != 0 {
				return bit
			}
			if len(cells) >= 63 {
				return unknown
			}
			bit := uint64(1) << len(cells)
			cells[k] = bit
			return bit
		}
		reachable := make([]bool, n)
		work := slices.Clone(v.touches)
		for len(work) > 0 {
			pc := work[len(work)-1]
			work = work[:len(work)-1]
			if reachable[pc] {
				continue
			}
			reachable[pc] = true
			i := &f.Code[pc]
			if i.Op == ir.OpJmp || i.Op == ir.OpJz {
				work = append(work, i.Target)
			}
			if i.Op != ir.OpJmp && i.Op != ir.OpRet && pc+1 < n {
				work = append(work, pc+1)
			}
		}
		clear(needed)
		clear(masks)
		v.live = make([]bool, n)
		for _, pc := range v.touches {
			v.live[pc] = true
			i := f.Code[pc]
			switch i.Op {
			case ir.OpIndLoad, ir.OpCall:
				needed[pc] = unknown
				work = append(work, pc)
			case ir.OpLoad, ir.OpALoad:
				if start, ok := indexed[pc]; ok {
					// Only predecessors on paths reaching the read need
					// storage. A branch that bypasses it may reuse the bytes.
					markPath(v.live, prev, start, pc)
					continue
				}
				needed[pc] = mask(i)
				work = append(work, pc)
			case ir.OpStore, ir.OpAStore:
				masks[pc] = mask(i) &^ unknown
			}
		}
		for len(work) > 0 {
			pc := work[len(work)-1]
			work = work[:len(work)-1]
			for _, pred := range prev[pc] {
				add := needed[pc] &^ (masks[pred] | needed[pred])
				if add != 0 && reachable[pred] {
					v.live[pred] = true
					needed[pred] |= add
					work = append(work, pred)
				}
			}
		}
	}
}

type activation struct {
	name  string
	level int // Zero is unreachable, negative means multiple priorities.
	calls []activationCall
	sites map[string][]int
}

type activationCall struct {
	callee *activation
	pc     int
}

type activations map[string]*activation

func callLifetimes(p *ir.Program) activations {
	g := make(activations, len(p.Funcs))
	nodes := make([]activation, len(p.Funcs))
	for j := range p.Funcs {
		f := &p.Funcs[j]
		nodes[j].name = f.Name
		g[f.Name] = &nodes[j]
	}
	resolve := func(name string) *activation {
		if g[name] == nil {
			g[name] = &activation{name: name}
		}
		return g[name]
	}
	for j := range p.Funcs {
		v := &nodes[j]
		for pc := range p.Funcs[j].Code {
			i := &p.Funcs[j].Code[pc]
			if i.Op == ir.OpCall {
				v.calls = append(v.calls, activationCall{resolve(i.Name), pc})
			}
		}
	}
	// Each function is visited once at its first priority and at most
	// once more if another priority reaches it. Ambiguity propagates to
	// all callees, independently of which owners need lifetime analysis.
	var visit func(*activation, int)
	visit = func(v *activation, level int) {
		if v.level == level || v.level == -1 {
			return
		}
		if v.level != 0 {
			level = -1
		}
		v.level = level
		for _, call := range v.calls {
			visit(call.callee, level)
		}
	}
	visit(resolve("main"), 1)
	for j, root := range p.ThreadRoots {
		visit(resolve(root), 11+j)
	}
	for vector, handler := range p.Interrupts {
		visit(resolve(handler), 2+p.IRQPriorities[vector])
	}
	return g
}

// Only owners of overlay candidates need descendant call sites. A
// diamond contributes one touch per caller PC, regardless of path count.
func (g activations) sitesFor(owner string) map[string][]int {
	v := g[owner]
	if v == nil || v.level == 0 || len(v.calls) == 0 {
		return nil
	}
	if v.sites != nil {
		return v.sites
	}
	v.sites = make(map[string][]int)
	var add func(*activation, int)
	add = func(child *activation, pc int) {
		sites := v.sites[child.name]
		if len(sites) > 0 && sites[len(sites)-1] == pc {
			return
		}
		v.sites[child.name] = append(sites, pc)
		for _, call := range child.calls {
			add(call.callee, pc)
		}
	}
	for _, call := range v.calls {
		add(call.callee, call.pc)
	}
	return v.sites
}

// Summarize the calls that overlap this lifetime once for all siblings
// and all placement attempts in the same search candidate.
func (g activations) prepare(v *lifetime) {
	if v.prepared {
		return
	}
	v.prepared = true
	v.level = -1
	if owner := g[v.owner]; owner != nil && owner.level != 0 {
		v.level = owner.level
	}
	for child, sites := range g.sitesFor(v.owner) {
		for _, pc := range sites {
			if v.at(pc) {
				if v.blocked == nil {
					v.blocked = make(map[string]bool)
				}
				v.blocked[child] = true
				break
			}
		}
	}
}

func (g activations) conflict(a, b *lifetime) bool {
	if a.owner == b.owner {
		if a.exposed || b.exposed {
			return true
		}
		for pc, v := range a.live {
			if v && b.live[pc] {
				return true
			}
		}
		return false
	}
	// Main and every distinct priority may be suspended by a handler.
	g.prepare(a)
	g.prepare(b)
	return a.level < 0 || a.level != b.level || a.blocked[b.owner] || b.blocked[a.owner]
}

// Keep all object identities through instruction selection. Only the
// placement solver sees a single reservation for each set of overlays.
type overlays struct {
	deferred bool
	slots    []place.Object
	aliases  map[string]string
	offsets  map[string]int
	life     map[string]*lifetime
	graph    activations
}

// Each spill adds whole storage objects to one candidate. Pointer tracking
// depends on the set of objects in a function, so reanalyze that entire
// function whenever it gains an object. Call sites refer to the original IR.
type overlayPlanner struct {
	bounds           map[string]bound
	widths           map[string]int
	volatile, unions map[string]bool
	original         *ir.Program
	owner            map[string]string
	graph            activations
	captures         *captures
	values           *ir.MemoryValues
	life             map[string]*lifetime
}

func (p *overlayPlanner) plan(objects []place.Object, members map[string][]string, tight bool) overlays {
	if p.owner == nil {
		p.owner = map[string]string{}
		for _, f := range p.original.Funcs {
			for _, l := range f.Locals {
				p.owner[l.Name] = f.Name
			}
		}
	}
	o := overlays{slots: objects, life: map[string]*lifetime{}}
	var candidates []place.Object
	byFunc := map[string]map[string]*lifetime{}
	for _, obj := range objects {
		if obj.Bit || obj.Fixed != place.Unspecified {
			continue
		}
		names := members[obj.Name]
		fn := p.owner[names[0]]
		if fn == "" {
			continue
		}
		if p.life[obj.Name] == nil {
			byFunc[fn] = nil
		}
		candidates = append(candidates, obj)
	}
	if len(candidates) < 2 {
		for _, obj := range candidates {
			o.life[obj.Name] = &lifetime{owner: p.owner[members[obj.Name][0]]}
		}
		return o
	}
	if p.life == nil {
		p.graph = callLifetimes(p.original)
		p.captures = pointerCaptures(p.original)
	}
	o.graph = p.graph
	uses := map[string]*lifetime{}
	for _, obj := range candidates {
		names := members[obj.Name]
		fn := p.owner[names[0]]
		if _, changed := byFunc[fn]; !changed {
			o.life[obj.Name] = p.life[obj.Name]
			continue
		}
		v := &lifetime{owner: fn}
		if byFunc[fn] == nil {
			byFunc[fn] = map[string]*lifetime{}
		}
		for _, name := range names {
			uses[name] = v
			byFunc[fn][name] = v
		}
		o.life[obj.Name] = v
	}
	if len(uses) != 0 {
		for _, f := range p.original.Funcs {
			o.descendantUses(f, uses, p.captures)
		}
		for _, f := range p.original.Funcs {
			p.liveObjects(f, byFunc[f.Name])
		}
	}
	p.life = o.life
	o.assignSlots(objects, candidates, tight)
	return o
}

func (o *overlays) assignSlots(objects, candidates []place.Object, tight bool) {
	o.aliases = map[string]string{}
	o.offsets = map[string]int{}
	slices.SortStableFunc(candidates, func(a, b place.Object) int { return cmp.Compare(b.Size, a.Size) })
	// A sibling with several live buffers can occupy distinct subranges
	// of a single larger buffer. Try tight fits before larger reservations.
	type reservation struct {
		name        string
		start, size int
		life        *lifetime
	}
	var groups [][]reservation
	for _, obj := range candidates {
		slot := reservation{name: obj.Name, size: obj.Size, life: o.life[obj.Name]}
		placed := false
		for j := len(groups) - 1; j >= 0; j-- {
			group := groups[j]
			// Preserve access to faster regions for small objects. Under
			// capacity pressure even a byte can use a hole in a large buffer.
			if !tight && ((obj.Size <= 120 && group[0].size > 120) || (obj.Size <= 128 && group[0].size > 128)) {
				o.deferred = true
				continue
			}
			at := 0
			for _, x := range group {
				start := x.start
				if at+obj.Size <= start {
					break
				}
				if at < start+x.size && o.graph.conflict(slot.life, x.life) {
					at = start + x.size
				}
			}
			if at+obj.Size > group[0].size {
				continue
			}
			o.aliases[obj.Name] = group[0].name
			o.offsets[obj.Name] = at
			k := len(group)
			for k > 1 && group[k-1].start > at {
				k--
			}
			slot.start = at
			groups[j] = slices.Insert(group, k, slot)
			placed = true
			break
		}
		if !placed {
			groups = append(groups, []reservation{slot})
		}
	}
	if len(o.aliases) == 0 {
		return
	}
	extra := map[string]int{}
	for _, obj := range candidates {
		if root := o.aliases[obj.Name]; root != "" {
			extra[root] += obj.Accesses
		}
	}
	o.slots = make([]place.Object, 0, len(objects)-len(o.aliases)+1)
	for _, obj := range objects {
		if o.aliases[obj.Name] != "" {
			continue
		}
		obj.Accesses += extra[obj.Name]
		o.slots = append(o.slots, obj)
	}
}

func (o overlays) expand(r place.Result) {
	for name, root := range o.aliases {
		loc := r.Locations[root]
		loc.Address += o.offsets[name]
		r.Locations[name] = loc
	}
}

// Audit all physical intersections independently of the packing order.
func (o overlays) check(objects []place.Object, r place.Result) error {
	if len(o.aliases) == 0 {
		return nil
	}
	sizes := map[string]int{}
	for _, x := range o.slots {
		sizes[x.Name] = x.Size
	}
	for j, a := range objects {
		x := r.Locations[a.Name]
		if root := o.aliases[a.Name]; root != "" {
			base := r.Locations[root]
			if x.Space != base.Space || x.Address < base.Address || x.Address+a.Size > base.Address+sizes[root] {
				return fmt.Errorf("invalid overlay for %s", a.Name)
			}
		}
		if o.life[a.Name] == nil {
			continue
		}
		for _, b := range objects[:j] {
			y := r.Locations[b.Name]
			if x.Space == y.Space && x.Address < y.Address+b.Size && y.Address < x.Address+a.Size && (o.life[b.Name] == nil || o.graph.conflict(o.life[a.Name], o.life[b.Name])) {
				return fmt.Errorf("live objects overlap: %s and %s", a.Name, b.Name)
			}
		}
	}
	return nil
}

// Bring sharing opportunities into placement even when the original
// frames fit DATA. Sibling frames already overlap, so leave those alone
// unless they also share with an ancestor or within their own function.
func sharedAggregates(p *ir.Program) *ir.Program {
	var objects []place.Object
	members := map[string][]string{}
	index := map[string]int{}
	for j, f := range p.Funcs {
		if len(f.Objects) == 0 {
			continue
		}
		eligible, _ := spillCandidates(f)
		for _, obj := range f.Objects {
			if !eligible[obj.Members[0]] {
				continue
			}
			objects = append(objects, place.Object{Name: obj.Name, Size: obj.Size})
			members[obj.Name] = obj.Members
			index[obj.Name] = j
		}
	}
	if len(objects) < 2 {
		return p
	}
	o := (&overlayPlanner{original: p}).plan(objects, members, false)
	selected := map[int]map[string]bool{}
	for name, root := range o.aliases {
		a, b := o.life[name].owner, o.life[root].owner
		if a != b && len(o.graph.sitesFor(a)[b]) == 0 && len(o.graph.sitesFor(b)[a]) == 0 {
			continue
		}
		for _, key := range []string{name, root} {
			j := index[key]
			if selected[j] == nil {
				selected[j] = map[string]bool{}
			}
			for _, member := range members[key] {
				selected[j][member] = true
			}
		}
	}
	if len(selected) == 0 {
		return p
	}
	return liftLocals(p, selected)
}
