package mcs51

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"sync"

	"github.com/addrummond/djnz51/internal/ir"
)

// During inlining, intact functions share all their immutable slices
// with the input. A splice or a spill replaces the affected slices.
// Identity is only a shortcut within this build of immutable variants.
// Persistent keys use typed contents independently of source numbering.
type functionFacts struct {
	dynamicEmission         bool
	fn                      ir.Func
	key, boundsKey, sources digest
	inputs, names           []string
	outputs                 []boundOutput
	calls                   []string
	returns                 bool
	registers               registerFacts
}
type boundOutput struct {
	name  string
	id    int
	store bool
}

func sameSlice[T any](a, b []T) bool { return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0]) }

func (m *searchMemo) factsFor(f ir.Func) *functionFacts {
	if len(f.Code) != 0 {
		if x := m.roots[&f.Code[0]]; x != nil && x.matches(f) {
			return x
		}
	}
	return summarize(f)
}

// Finalists can have different bodies for the same function name.
// Build one read-only index before starting any exclusion workers.
// As in placementSummary, shared code alone doesn't prove a match.
func (m *searchMemo) prepareRoots(programs ...*ir.Program) {
	m.roots = make(map[*ir.Inst]*functionFacts)
	for _, p := range programs {
		for _, f := range p.Funcs {
			if len(f.Code) != 0 {
				m.roots[&f.Code[0]] = m.factsFor(f)
			}
		}
	}
}

// Share only within passes that operate on immutable program variants.
// Standalone selection callers can edit their instruction slices in place.
func (m *searchMemo) placementSummary(f ir.Func) *functionFacts {
	if len(f.Code) == 0 || !m.survey && !m.schedule && m.roots == nil {
		return summarize(f)
	}
	// Most exclusion trials retain the original body. Cached sibling
	// expansions can also share code, so check the bounded cache on a miss.
	key := &f.Code[0]
	if x := m.roots[key]; x != nil && x.matches(f) {
		return x
	}
	if m.parent != nil {
		m = m.parent
	}
	if v, ok := m.summaries.Load(key); ok && v.(*functionFacts).matches(f) {
		return v.(*functionFacts)
	}
	x := summarize(f)
	if m.summaryBudget.admit(&m.summaries, int64(len(f.Code)+1)*512, 32<<20) {
		m.summaries.Store(key, x)
	}
	return x
}

// A placement retry only lifts storage. The unchanged functions retain
// their instruction slices until this candidate finishes.
func (m *searchMemo) placementFacts(p *ir.Program, facts []*functionFacts) []*functionFacts {
	if m == nil {
		return nil
	}
	if facts == nil {
		facts = make([]*functionFacts, len(p.Funcs))
	}
	for j, f := range p.Funcs {
		if facts[j] == nil || !facts[j].matches(f) {
			facts[j] = m.placementSummary(f)
		}
	}
	return facts
}

func (x *functionFacts) matches(f ir.Func) bool {
	g := x.fn
	return f.Name == g.Name && sameSlice(f.Code, g.Code) &&
		sameSlice(f.Temps, g.Temps) &&
		sameSlice(f.Objects, g.Objects) &&
		sameSlice(f.Locals, g.Locals) &&
		sameSlice(f.Params, g.Params) &&
		sameSlice(f.Arguments, g.Arguments) &&
		f.Recursion == g.Recursion && f.Ret == g.Ret && f.Hot == g.Hot &&
		f.AccessWeight == g.AccessWeight && f.File == g.File &&
		f.Inline == g.Inline && f.Internal == g.Internal && f.SharedFrame == g.SharedFrame && f.HotDisabled == g.HotDisabled
}

// Matcher success depends on typed instructions, not their position in
// the linked source table. Emitters can capture those positions, though.
// Keep a separate digest for the build-local plan and never modify the
// caller's shared instruction slice.
type selectionScratch struct {
	code, refs []byte
}

var selectionBuffers = sync.Pool{New: func() any { return new(selectionScratch) }}

func (x *functionFacts) fingerprint(f ir.Func) {
	const blockSize = 16 << 10
	b := selectionBuffers.Get().(*selectionScratch)
	defer func() {
		if cap(b.code)+cap(b.refs) <= 4<<20 {
			selectionBuffers.Put(b)
		}
	}()
	// Hash the header before filling the instruction buffer so long
	// inlining trials can feed the same hash a block at a time.
	code := f.Code
	f.Code = nil
	h := sha256.New()
	if err := json.NewEncoder(h).Encode(f); err != nil {
		panic(err)
	}
	b.code = b.code[:0]
	b.refs = b.refs[:0]
	for j := range code {
		i := &code[j]
		b.refs = binary.AppendVarint(b.refs, int64(i.Line))
		b.code = appendSelectionInst(b.code, i)
		if len(b.code) >= blockSize {
			h.Write(b.code)
			b.code = b.code[:0]
		}
	}
	x.sources = sha256.Sum256(b.refs)
	h.Write(b.code)
	h.Sum(x.key[:0])
	// The imported bounds key has its own encoding and ignores source
	// references. Reuse the hash and the instruction buffer after the
	// selection key has been finalized.
	h.Reset()
	buf := append(b.code[:0], "bounds-v2"...)
	put := func(n int) { buf = binary.AppendVarint(buf, int64(n)) }
	name := func(s string) { put(len(s)); buf = append(buf, s...) }
	name(f.Name)
	put(len(f.Temps))
	for _, t := range f.Temps {
		buf = append(buf, byte(t))
	}
	for j := range code {
		i := &code[j]
		buf = append(buf, byte(i.Op))
		name(i.Name)
		put(i.Dst)
		put(i.X)
		put(i.Y)
		buf = binary.AppendUvarint(buf, i.Value)
		put(len(i.Args))
		for _, v := range i.Args {
			put(v)
		}
		if len(buf) >= blockSize {
			h.Write(buf)
			buf = buf[:0]
		}
	}
	h.Write(buf)
	h.Sum(x.boundsKey[:0])
	b.code = buf[:0]
}

// Encode the common instruction fields without reflection or a copy of
// the whole IR. Length prefixes make names and operands self-delimiting.
// Uncommon instructions retain the full encoding, except for the source ID.
func appendSelectionInst(buf []byte, i *ir.Inst) []byte {
	if i.FastMultiply || i.Region != nil || i.InstExtra != nil || i.Atomic != nil || i.Bases != nil {
		v := *i
		v.Line = 0
		data, err := json.Marshal(v)
		if err != nil {
			panic(err)
		}
		buf = binary.AppendUvarint(append(buf, 0xff), uint64(len(data)))
		return append(buf, data...)
	}
	flags := boolValue(i.VAArg) | boolValue(i.Volatile)<<1 | boolValue(i.IntToPtr)<<2 | boolValue(i.WideIndex)<<3 | boolValue(i.FastShift)<<4 | boolValue(i.DepthLimit)<<5 | boolValue(i.CaseFirst)<<6
	buf = append(buf, flags, byte(i.Op))
	buf = binary.AppendVarint(buf, int64(i.Dst))
	buf = binary.AppendVarint(buf, int64(i.X))
	buf = binary.AppendVarint(buf, int64(i.Y))
	buf = binary.AppendUvarint(buf, i.Value)
	buf = binary.AppendVarint(buf, int64(i.Target))
	buf = binary.AppendVarint(buf, int64(i.Trips))
	buf = binary.AppendUvarint(buf, uint64(len(i.Name)))
	buf = append(buf, i.Name...)
	buf = binary.AppendUvarint(buf, uint64(len(i.Origin)))
	buf = append(buf, i.Origin...)
	if i.Args == nil {
		return append(buf, 0)
	}
	buf = binary.AppendUvarint(buf, uint64(len(i.Args))+1)
	for _, arg := range i.Args {
		buf = binary.AppendVarint(buf, int64(arg))
	}
	return buf
}

func summarize(f ir.Func) *functionFacts {
	x := &functionFacts{fn: f, registers: summarizeRegisters(f)}
	x.fingerprint(f)
	for _, i := range f.Code {
		if i.Op == ir.OpShl || i.Op == ir.OpShr || i.Op == ir.OpAsm || i.Optimization != nil || i.Region != nil {
			x.dynamicEmission = true
		}
		if name := boundInput(f.Name, i); name != "" {
			x.inputs = append(x.inputs, name)
		}
		if i.Name != "" {
			x.names = append(x.names, i.Name)
		}
		switch i.Op {
		case ir.OpStore:
			x.outputs = append(x.outputs, boundOutput{i.Name, i.X, true})
		case ir.OpCall:
			x.calls = append(x.calls, i.Name)
			for j, id := range i.Args {
				x.outputs = append(x.outputs, boundOutput{boundArg(i.Name, j), id, false})
			}
		case ir.OpRet:
			x.returns = true
			if i.X >= 0 {
				x.outputs = append(x.outputs, boundOutput{"#" + f.Name, i.X, false})
			}
		}
	}
	return x
}

type boundCache struct {
	entries  sync.Map
	budget   memoBudget
	previous map[digest][]byte
}

func appendBounds(buf []byte, inputs []string, limits map[string]bound) []byte {
	for _, name := range inputs {
		if v, ok := limits[name]; ok {
			buf = binary.AppendUvarint(append(buf, 1), uint64(v))
		} else {
			buf = append(buf, 0)
		}
	}
	return buf
}

// Only exported bounds are visible to other functions. Keep them in
// instruction order so the consumer supplies the names and alias policy.
func (m *searchMemo) exports(x *functionFacts, ids map[string]int, inputs []int, limits []bound) []bound {
	if len(x.outputs) == 0 {
		return nil
	}
	var scratch [256]byte
	buf := append(scratch[:0], x.boundsKey[:]...)
	for _, id := range inputs {
		if id == 0 || limits == nil {
			buf = append(buf, 0)
		} else {
			buf = binary.AppendUvarint(append(buf, 1), uint64(limits[id]))
		}
	}
	var key digest = sha256.Sum256(buf)
	c := &m.facts
	if v, ok := c.entries.Load(key); ok {
		if m.stats != nil {
			m.stats.boundReuse.local.Add(1)
		}
		return v.([]bound)
	}
	out := make([]bound, len(x.outputs))
	if data, ok := c.previous[key]; ok && len(data) == 8*len(out) {
		for i := range out {
			out[i] = bound(binary.LittleEndian.Uint64(data[8*i:]))
		}
		if m.stats != nil {
			m.stats.boundReuse.previous.Add(1)
		}
	} else {
		v := x.fn.UnsignedBounds(func(i ir.Inst) (bound, bool) {
			if limits == nil {
				return 0, false
			}
			id := ids[boundInput(x.fn.Name, i)]
			return limits[id], id != 0
		})
		for j, o := range x.outputs {
			out[j] = v[o.id]
		}
		if m.stats != nil {
			m.stats.boundMisses.Add(1)
		}
	}
	if c.budget.admit(&c.entries, int64(160+8*len(out)), 16<<20) {
		c.entries.Store(key, out)
	}
	return out
}

func (c *boundCache) save() []savedFact {
	var saved []savedFact
	c.entries.Range(func(k, v any) bool {
		out := v.([]bound)
		data := make([]byte, 8*len(out))
		for i, b := range out {
			binary.LittleEndian.PutUint64(data[8*i:], uint64(b))
		}
		saved = append(saved, savedFact{k.(digest), data})
		return true
	})
	return saved
}

type savedFact struct {
	Key  digest
	Data []byte
}
