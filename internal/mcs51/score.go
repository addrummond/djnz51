package mcs51

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"slices"
	"sync"
)

// A hint changes evaluation order only. A bound skips work only for a
// matching assembly stream and a fitting incumbent at least as good.
type scoreBook struct {
	previous map[digest]int
	current  sync.Map
	budget   memoBudget
}
type savedScore struct {
	Key   digest
	Value int
}

// Region trials can encounter the same candidate within one build.
func (b *scoreBook) lookup(k digest) int {
	return b.lookupScore(k, nil)
}

// Count matching scores even when the incumbent is too large to prune.
func (b *scoreBook) lookupScore(k digest, stats *BuildStats) int {
	var hits *cacheReuse
	if stats != nil {
		hits = &stats.scoreReuse
	}
	return b.lookupTracked(k, hits)
}

func (b *scoreBook) lookupTracked(k digest, hits *cacheReuse) int {
	v, local := b.current.Load(k)
	var n int
	if local {
		n = v.(int)
	} else {
		n = b.previous[k]
	}
	if hits != nil && n != 0 {
		hits.hit(local)
	}
	return n
}

func (b *scoreBook) record(k digest, n int) {
	if b.previous != nil && b.budget.admit(&b.current, 128, 16<<20) {
		b.current.Store(k, n)
	}
}
func (b *scoreBook) save() []savedScore {
	var out []savedScore
	b.current.Range(func(k, v any) bool {
		out = append(out, savedScore{k.(digest), v.(int)})
		return len(out) < 1<<17
	})
	return out
}

func (m *searchMemo) roundHint(names []string, keep hotSet) (digest, int) {
	if m == nil || m.scores.previous == nil {
		return digest{}, 0
	}
	data, _ := json.Marshal([][]string{names, keep})
	k := sha256.Sum256(append([]byte("round"), data...))
	if i := m.scores.previous[k]; i > 0 && i < len(names) {
		return k, i
	}
	return k, 0
}

// After register promotion and interrupt trimming, these immediate
// encodings participate only in equality tests. 8051 opcodes uniquely
// delimit instructions. Renaming the immediate bijectively per opcode
// and destination preserves all matching subsequences and tails. Keep
// SP's byte value distinct (outlineBytes), and leave switch XOR deltas,
// addresses, labels and branch displacements literal.
type immediateClasses struct {
	adds  [256]struct{ first, count int }
	loads [8][256]struct{ first, count int }
	ids   [270][256]byte
	next  [270]byte
}

func (c *immediateClasses) class(group, v int) byte {
	if v == 0x81 {
		return 0
	}
	if c.ids[group][v] == 0 {
		c.next[group]++
		c.ids[group][v] = c.next[group]
	}
	return c.ids[group][v]
}

var classPool = sync.Pool{New: func() any { return new(immediateClasses) }}

func (m *searchMemo) assemblyKey(a *Asm, eligible map[string]bool, probe *Map) (digest, bool) {
	if m.stats != nil {
		defer m.stats.scoreKeys.measure()()
	}
	if probe != nil {
		return a.probeKey(eligible, *probe)
	}
	return a.scoreKey(eligible)
}

// Local code blocks helper extraction and tail sharing. Both cost keys
// must preserve the boundaries, including marks on labels inside loops.
func (n *node) scoreKind() byte {
	return byte(n.kind) | boolValue(n.localCode)<<7
}

func (a *Asm) scoreKey(eligible map[string]bool) (digest, bool) {
	c := classPool.Get().(*immediateClasses)
	defer func() { *c = immediateClasses{}; classPool.Put(c) }()
	buf, _ := layoutBuffers.Get().([]byte)
	defer func() {
		if cap(buf) <= 4<<20 {
			layoutBuffers.Put(buf[:0])
		}
	}()
	// Opcode numbers are scoped to the compiler build by the cache namespace.
	buf = slices.Grow(buf, len(a.nodes)*8)
	buf = append(buf, "outline"...)
	for i := range a.nodes {
		n := &a.nodes[i]
		if n.longBranch || n.pageBranch || n.via != 0 {
			return digest{}, false
		}
		if n.op == opADDI && len(n.args) == 1 && uint(n.args[0]) < 256 {
			sites := &c.adds[n.args[0]]
			if sites.count == 0 {
				sites.first = i
			}
			sites.count++
		}
		if n.op == opMOVRI {
			if len(n.args) != 2 || uint(n.args[0]) > 7 || uint(n.args[1]) > 255 {
				return digest{}, false
			}
			sites := &c.loads[n.args[0]][n.args[1]]
			if sites.count == 0 {
				sites.first = i
			}
			sites.count++
		}
	}
	put := func(s string) { buf = binary.AppendUvarint(buf, uint64(len(s))); buf = append(buf, s...) }
	for i := range a.nodes {
		n := &a.nodes[i]
		buf = append(buf, n.scoreKind())
		put(n.label)
		if n.kind == labelNode {
			buf = append(buf, boolValue(eligible[n.label]))
			continue
		}
		if n.kind == orgNode {
			buf = binary.AppendVarint(buf, int64(n.org))
			continue
		}
		flags := boolValue(n.trap() != "") | boolValue(n.caseTest)<<1 | boolValue(n.bitTest)<<2 |
			boolValue(n.fixup() != nil)<<3 | boolValue(n.inline() != nil)<<4
		buf = append(buf, byte(n.op), flags)
		if fix := n.fixup(); fix != nil {
			put(fix.base)
			buf = binary.AppendVarint(buf, int64(fix.addend))
			buf = binary.AppendVarint(buf, int64(fix.shift))
		}
		if code := n.inline(); code != nil {
			buf = binary.AppendUvarint(buf, uint64(len(code.data)))
			buf = append(buf, code.data...)
		}
		buf = binary.AppendUvarint(buf, uint64(len(n.args)))
		group := -1
		switch n.op {
		case opMOVDI:
			if len(n.args) != 2 || uint(n.args[0]) > 255 {
				return digest{}, false
			}
			group = n.args[0]
		case opMOVRI:
			r, v := n.args[0], n.args[1]
			sites := c.loads[r][v]
			id := sites.first + 1
			if v == 0x81 {
				id = 0
			} else if sites.count == 2 && i != sites.first && disjointLoads(a.nodes, sites.first, i) {
				id = i + 1
			}
			buf = binary.AppendUvarint(append(buf, byte(r)), uint64(id))
			continue
		case opMOVAI:
			group = 264
		case opADDI:
			if len(n.args) != 1 || uint(n.args[0]) > 255 {
				return digest{}, false
			}
			v := n.args[0]
			sites := c.adds[v]
			id := sites.first + 1
			if v == 0x81 {
				id = 0
			} else if sites.count == 2 && i != sites.first && independentAdds(a.nodes, sites.first, i) {
				id = i + 1
			}
			buf = binary.AppendUvarint(buf, uint64(id))
			continue
		case opADDCI:
			group = 266
		case opSUBBI:
			group = 267
		case opANLI:
			group = 268
		case opORLI:
			group = 269
		}
		for j, v := range n.args {
			if n.op == opMOVDPTR {
				buf = binary.AppendVarint(buf, int64(v))
				continue
			}
			if v < 0 || v > 255 {
				return digest{}, false
			}
			if group >= 0 && j == len(n.args)-1 {
				buf = append(buf, c.class(group, v))
			} else {
				buf = append(buf, byte(v))
			}
		}
	}
	return sha256.Sum256(buf), true
}

func (a *Asm) probeKey(eligible map[string]bool, m Map) (digest, bool) {
	k, ok := a.scoreKey(eligible)
	if !ok {
		return digest{}, false
	}
	var key [5 + sha256.Size + 8]byte
	copy(key[:], "probe")
	copy(key[5:], k[:])
	binary.LittleEndian.PutUint64(key[5+sha256.Size:], uint64(m.Device().FlashBytes))
	if len(m.FixedCode) == 0 {
		return sha256.Sum256(key[:]), true
	}
	b, _ := json.Marshal(m.FixedCode)
	return sha256.Sum256(append(key[:], b...)), true
}

// A two-byte MOV Rn,#imm needs at least two more bytes to participate
// in a shared sequence. When only two sites exist, compare the next
// opcode and enough preceding opcodes to rule out every such sequence.
// An intervening outline can replace a neighbour with a call, but two
// equal new calls would require equal original sequences. Exclude call
// and return neighbours so tail-call conversion cannot create a match.
func disjointLoads(nodes []node, x, y int) bool {
	step := func(i, d int) int {
		i += d
		for i >= 0 && i < len(nodes) && nodes[i].kind == labelNode {
			i += d
		}
		return i
	}
	opcode := func(i int) int {
		if i < 0 || i >= len(nodes) {
			return -1
		}
		n := nodes[i]
		if n.op == opCJNER {
			return 0xb8
		}
		if b := outlineBytes(n); len(b) > 0 {
			return int(b[0])
		}
		return -1
	}
	u, v := opcode(step(x, 1)), opcode(step(y, 1))
	if u < 0 || v < 0 || u == v {
		return false
	}
	for left := 2; left > 0; {
		x, y = step(x, -1), step(y, -1)
		u, v = opcode(x), opcode(y)
		if u < 0 || v < 0 {
			return false
		}
		if u != v {
			return true
		}
		left -= nodes[x].width()
	}
	return false
}

func stackBoundKey(key digest) digest {
	return sha256.Sum256(append([]byte("stack-bound"), key[:]...))
}

// A validated loss can answer a tighter stack comparison. It cannot
// supply an exact score for an unrestricted probe. Either kind of hit
// leaves the current map in place. A finalist still needs a fresh link.
func (m *searchMemo) reuseProbe(key digest, limit int, early bool, rebuild func() (Output, error)) (*probe, error) {
	var hits *cacheReuse
	if m.stats != nil {
		hits = &m.stats.scoreReuse
		if early {
			hits = &m.stats.registerReuse
		}
	}
	if score := m.scores.lookupTracked(key, hits); score >= 2 {
		m.scores.record(key, score)
		return &probe{size: score >> 1, overflow: score&1 != 0, rebuild: rebuild}, nil
	}
	if limit > 0 && m.scores.lookupTracked(stackBoundKey(key), hits) >= limit {
		return nil, errNoGain
	}
	return nil, nil
}

func (m *searchMemo) recordProbe(key digest, limit int, result Output, failure error) {
	if limit > 0 && failure == errNoGain {
		m.scores.record(stackBoundKey(key), limit)
	} else if failure == nil {
		m.scores.record(key, result.size()<<1|int(boolValue(!fitsFlash(result))))
	}
}

// Signed comparisons often lower to XOR, ADD, then a carry branch.
// Two equal additions can share at most the four bytes of XOR and ADD
// if the preceding opcodes differ and the forward branches must include
// different fallthrough opcodes. Four bytes at two sites cannot pay for
// two calls and a helper. The branch also blocks tail folding. Replacing
// either neighbour with a shared call preserves the distinction because
// equal calls require matching bodies. Keep larger classes intact.
func independentAdds(nodes []node, x, y int) bool {
	context := func(i int) (int, int) {
		step := func(i, d int) int {
			i += d
			for i >= 0 && i < len(nodes) && nodes[i].kind == labelNode {
				i += d
			}
			return i
		}
		start := step(i, -1)
		if start < 0 || nodes[start].op != opXRLI {
			return -1, -1
		}
		left := step(start, -1)
		branch := step(i, 1)
		if left < 0 || branch >= len(nodes) || nodes[branch].op != opJNC && nodes[branch].op != opJC {
			return -1, -1
		}
		right := step(branch, 1)
		if right >= len(nodes) {
			return -1, -1
		}
		found := false
		for j := right + 1; j < min(len(nodes), right+128); j++ {
			if nodes[j].kind == labelNode && nodes[j].label == nodes[branch].label {
				found = true
				break
			}
		}
		if !found {
			return -1, -1
		}
		l, r := outlineBytes(nodes[left]), outlineBytes(nodes[right])
		if len(l) == 0 || len(r) == 0 {
			return -1, -1
		}
		return int(l[0]), int(r[0])
	}
	l, r := context(x)
	a, b := context(y)
	return l >= 0 && a >= 0 && l != a && r != b
}
