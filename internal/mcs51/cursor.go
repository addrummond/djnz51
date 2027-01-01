package mcs51

// Registers in here and next index the byte at R0 and R0+1 respectively.
// Keep the base literal separate. Register search keys preserve equality
// of ADD immediates, not distances between them.
type idataCursor struct {
	base       int
	here, next byte
	equal      [8]byte // Other registers holding the same index.
}

func (c *idataCursor) forget(mask byte) {
	if mask&1 != 0 {
		c.here, c.next = 0, 0
	}
	c.here &^= mask
	c.next &^= mask
	for r := 1; r < 8; r++ {
		c.equal[r] &^= mask
		if mask&(1<<r) != 0 {
			c.equal[r] = 0
		}
	}
}

func (c *idataCursor) transfer(n *node) {
	switch n.op {
	case opMOVRD, opMOVDR, opMOVDD:
		dst, src := n.args[0], n.args[1]
		if dst == src || dst >= 8 {
			return
		}
		c.forget(1 << dst)
		if dst == 0 || src == 0 || src >= 8 {
			return
		}
		group := c.equal[src] | 1<<src
		for r := 1; r < 8; r++ {
			if group&(1<<r) != 0 {
				c.equal[r] |= 1 << dst
			}
		}
		c.equal[dst] = group
		if c.here&group != 0 {
			c.here |= 1 << dst
		}
		if c.next&group != 0 {
			c.next |= 1 << dst
		}
	case opINCR, opINC:
		bit := byte(1 << n.args[0])
		advance := c.here & bit
		c.forget(bit)
		c.next |= advance
	case opMOVAtR0D, opMOVAtR0I, opMOVAAtR0, opMOVAtR0A, opMOVAR, opMOVAD:
		// No register changes.
	case opRET, opRETI, opCALL, opLCALL, opDB, opINLINE:
		*c = idataCursor{}
	default:
		if mask := occupiedRegisters(n); mask != 0 {
			c.forget(mask)
		}
	}
}

func (c *idataCursor) meet(other idataCursor) {
	for i := range c.equal {
		c.equal[i] &= other.equal[i]
	}
	if c.base != other.base {
		c.here, c.next = 0, 0
		return
	}
	c.here &= other.here
	c.next &= other.next
}

// The address calculation defines A and carry as well as R0. Compute
// liveness after promotion, including implicit accumulator and R0 uses.
// Calls and unclassified instructions are barriers.
func cursorLiveness(a *Asm, live []byteSet, result byte, drop []bool) {
	clear(live)
	const all = ^uint64(0)
	barrier := byteSet{all, all, all, all}
	live[len(a.nodes)] = barrier
	solveLive(live, func(e branchEdge) bool { return live[e.from].union(live[e.to]) != live[e.from] }, func(i int) (byteSet, int) {
		n := &a.nodes[i]
		v := live[i+1]
		if n.kind == labelNode || drop != nil && drop[i] {
			return v, -1
		}
		t := -1
		switch n.op {
		case opRET:
			return byteSet{uint64(result | n.callLive)}, -1
		case opCALL, opLCALL, opINLINE:
			return barrier, -1
		case opJMP, opLJMP, opSJMP:
			t = a.refs.positions[n.ordinal]
			return live[t], t
		case opCJNEA, opCJNER:
			t = a.refs.positions[n.ordinal]
			v = v.union(live[t])
			if n.op == opCJNEA {
				v.include(acc)
			} else {
				v.include(n.args[0])
			}
			return v, t
		case opJC, opJNC, opJZ, opJNZ, opJB, opJNB, opCJNE, opDJNZR0, opDJNZ:
			t = a.refs.positions[n.ordinal]
			v = v.union(live[t])
		}
		v, _ = beforeMove(n, v, byteSet{}, nil)
		return v, t
	})
}

func idataAccess(op opcode) bool {
	switch op {
	case opMOVAtR0D, opMOVAtR0I, opMOVAtR0A, opMOVAAtR0, opMOVDAtR0:
		return true
	}
	return false
}

// Allocate already strength-reduced byte addresses to R0 and optionally
// R1. A second stream can store a direct byte via @R1 while a source
// keeps using @R0. Require one entry, one exit and no other uses of the
// old or new registers. Both cursors die on exit.
func cursorLoop(a *Asm, end int, live []byteSet, drop []bool, incoming []int) {
	nodes := a.nodes
	back := nodes[end]
	start := a.refs.positions[back.ordinal]
	if start >= end || end-start > 64 || incoming[back.ordinal] != 1 {
		return
	}
	type stream struct{ reg, init, load, access, step int }
	var streams [2]stream
	count := 0
	var busy byte
	for i := start + 1; i < end; i++ {
		n := nodes[i]
		if n.kind == labelNode && !a.refs.targets[n.ordinal] {
			continue
		}
		if n.kind != instructionNode || n.label != "" || n.op == opINLINE || n.op == opRET || n.op == opRETI || n.op == opDB || n.extra != nil || drop[i] {
			return
		}
		if n.op == opMOVRD && n.args[0] == 0 && n.args[1] > 0 && n.args[1] < 8 {
			if count == 2 || count == 1 && (streams[0].access == 0 || n.args[1] == streams[0].reg) {
				return
			}
			streams[count] = stream{reg: n.args[1], load: i, init: -1}
			count++
			continue
		}
		if idataAccess(n.op) {
			if count == 0 || count == 2 && n.op != opMOVAtR0D {
				return
			}
			s := &streams[count-1]
			if s.access != 0 || s.step != 0 {
				return
			}
			s.access = i
			if directArgs(n) > 0 {
				busy |= 1 << n.args[0]
			}
			continue
		}
		if n.op == opINCR {
			j := 0
			for j < count && streams[j].reg != n.args[0] {
				j++
			}
			if j < count {
				if streams[j].step != 0 || streams[j].access == 0 {
					return
				}
				streams[j].step = i
				continue
			}
		}
		busy |= occupiedRegisters(&n)
	}
	if count == 0 {
		return
	}
	busy |= byte(live[end+1][0]) | 1<<back.args[0]
	for r, s := range streams[:count] {
		if s.step == 0 || busy&(1<<r|1<<s.reg) != 0 || count == 2 && s.reg == 1 {
			return
		}
		for i := start - 1; i >= 0 && start-i <= 12; i-- {
			n := &nodes[i]
			if n.kind == labelNode && !a.refs.targets[n.ordinal] {
				continue
			}
			if n.op != opMOVRI || n.args[0] < count || n.extra != nil {
				return
			}
			if n.args[0] == s.reg {
				streams[r].init = i
				break
			}
		}
		if streams[r].init < 0 {
			return
		}
	}
	for r, s := range streams[:count] {
		nodes[s.init].args = []int{r, nodes[s.init].args[1]}
		nodes[s.step].args = []int{r}
		drop[s.load] = true
		if r == 1 {
			nodes[s.access].op = opMOVAtR1D
		}
	}
}

// Recognize address setup after register allocation. Skip only labels
// with no incoming edges. A computed address can survive diamonds when
// every incoming path gives R0 the same relation to the index.
func reuseIDATA(a *Asm, results map[string]byte) {
	nodes := a.nodes
	if a.skipPeephole || !peepholeAllowed(a) {
		return
	}
	// Count incoming edges globally, but only solve liveness in bodies
	// with an R0 setup followed by an indirect access.
	type span struct {
		start, end int
		result     byte
	}
	var local [16]span
	bodies := local[:0]
	refs := a.refs
	incoming := resizeScratch(&refs.next, len(refs.targets))
	clear(incoming)
	clear(refs.targets)
	current := span{result: 0xff}
	setup := false
	for i := range nodes {
		n := &nodes[i]
		if n.kind == labelNode {
			if !n.marker {
				if mask, ok := results[n.label]; ok {
					if current.end != 0 {
						current.end = i
						bodies = append(bodies, current)
					}
					current = span{start: i, result: mask}
					setup = false
				}
			}
			continue
		}
		if n.ordinal != 0 && n.kind == instructionNode {
			incoming[n.ordinal]++
			refs.targets[n.ordinal] = true
		}
		switch n.op {
		case opMOVR0A:
			setup = true
		case opMOVRA, opMOVRD:
			setup = setup || n.args[0] == 0
		default:
			if setup && idataAccess(n.op) {
				current.end = len(nodes)
			}
		}
	}
	if current.end != 0 {
		bodies = append(bodies, current)
	}
	if len(bodies) == 0 {
		return
	}
	scratch := a.owner.borrowMoves()
	defer a.owner.recycleMoves(scratch)
	out := nodes[:0]
	start := 0
	for _, body := range bodies {
		part := Asm{nodes: nodes[body.start:body.end], refs: refs}
		cursorBody(&part, body.result, incoming, scratch)
		if len(part.nodes) != body.end-body.start {
			out = append(out, nodes[start:body.start]...)
			out = append(out, part.nodes...)
			start = body.end
		}
	}
	if start != 0 {
		a.nodes = append(out, nodes[start:]...)
	}
}

func cursorBody(a *Asm, result byte, incoming []int, scratch *moveScratch) {
	nodes, refs := a.nodes, a.refs
	target := refs.targets
	for i := range nodes {
		n := &nodes[i]
		if n.kind == labelNode && n.ordinal != 0 {
			refs.positions[n.ordinal] = i
		}
	}
	// A jump to a shared exit needs liveness from outside this body.
	for i := range nodes {
		n := &nodes[i]
		if n.kind == instructionNode && n.label != "" && !n.externalOperand() {
			j := refs.positions[n.ordinal]
			if n.ordinal == 0 || j >= len(nodes) || nodes[j].kind != labelNode || nodes[j].ordinal != n.ordinal {
				return
			}
		}
	}
	live := resizeScratch(&scratch.live, len(nodes)+1)
	cursorLiveness(a, live, result, nil)
	advanced := false
	drop := resizeScratch(&scratch.drop, len(nodes))
	clear(drop)
	for i := range nodes {
		if nodes[i].op == opDJNZ {
			cursorLoop(a, i, live, drop, incoming)
		}
	}
	var carry []bool
	carryNeeded := func(i int) bool {
		if carry == nil {
			carry = carryLive(nodes, func(x *node) (int, bool) {
				j := refs.positions[x.ordinal]
				return j, x.ordinal != 0 && j < len(nodes) && nodes[j].kind == labelNode && nodes[j].ordinal == x.ordinal
			})
		}
		return carry[i+1]
	}
	type join struct {
		c     idataCursor
		count int
	}
	edges := make(map[uint32]join)
	var c idataCursor
	falls := true
	var prev [5]int
	depth := 0
	for i := range nodes {
		n := &nodes[i]
		if drop[i] {
			continue
		}
		if n.kind == labelNode {
			if !target[n.ordinal] {
				continue
			}
			e := edges[n.ordinal]
			if e.count != incoming[n.ordinal] {
				c = idataCursor{}
			} else if falls {
				c.meet(e.c)
			} else {
				c = e.c
			}
			depth = 0
			falls = true
			continue
		}
		if n.label != "" && (carryBehavior(n.op) == branchCarry || n.op == opJC || n.op == opJNC || n.op == opCJNE) {
			if n.op == opDJNZR0 {
				c.forget(1)
			} else if n.op == opDJNZ {
				c.forget(1 << n.args[0])
			}
			if refs.positions[n.ordinal] > i && c != (idataCursor{}) {
				e := edges[n.ordinal]
				if e.count == 0 {
					e.c = c
				} else {
					e.c.meet(c)
				}
				e.count++
				edges[n.ordinal] = e
			}
			falls = n.op != opJMP && n.op != opSJMP && n.op != opLJMP
			if !falls {
				c = idataCursor{}
			}
			depth = 0
			continue
		}
		falls = true
		if n.extra != nil || n.kind != instructionNode {
			c = idataCursor{}
			depth = 0
			continue
		}
		window := prev[max(0, 5-depth):]
		if n.op == opMOVRA && n.args[0] == 0 || n.op == opMOVR0A {
			old := c
			c.forget(1)
			if len(window) >= 2 && nodes[prev[4]].op == opADDI && nodes[prev[3]].op == opMOVAR {
				load, add := prev[3], prev[4]
				r := cursorIndex(nodes, window[:len(window)-2], load, live, drop)
				if r != 0 {
					c.base = nodes[add].args[0]
					c.here = c.equal[r] | 1<<r
					if old.base == c.base && old.next&(1<<r) != 0 && !live[i+1].has(acc) && !carryNeeded(i) {
						drop[load], drop[add] = true, true
						advanced = true
						n.op, n.args = opINCR, []int{0}
					}
				}
			}
		} else {
			c.transfer(n)
		}
		copy(prev[:], prev[1:])
		prev[4] = i
		depth++
	}
	// Advancing R0 can make a saved index dead even across a branch.
	if advanced {
		cursorLiveness(a, live, result, drop)
		for i := range nodes {
			n := &nodes[i]
			if (n.op == opMOVDR || n.op == opMOVRD) && n.extra == nil && n.args[0] < 8 && n.args[1] < 8 && !live[i+1].has(n.args[0]) {
				drop[i] = true
			}
		}
	}
	out := nodes[:0]
	for i := range nodes {
		if !drop[i] {
			out = retainNode(out, nodes, i)
		}
	}
	a.nodes = out
}

// A temporary copy of the index may precede a separate value load.
func cursorIndex(nodes []node, prev []int, load int, live []byteSet, drop []bool) int {
	r := nodes[load].args[0]
	if live[load+1].has(r) {
		return r
	}
	for j := len(prev) - 1; j >= max(0, len(prev)-2); j-- {
		k := prev[j]
		x := nodes[k]
		if x.op != opMOVRD || drop[k] {
			break
		}
		if x.args[0] == r {
			src := x.args[1]
			if src > 0 && src < 8 && (j+1 == len(prev) || nodes[prev[j+1]].args[0] != src) {
				nodes[load].args = []int{src}
				drop[k] = true
				return src
			}
			break
		}
		if x.args[1] == r {
			break
		}
	}
	return r
}
